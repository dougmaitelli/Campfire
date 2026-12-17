//go:build !production

package devspark

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"os"
	"strings"

	"campfire/internal/shared/agentidentity"
	spark "campfire/internal/spark/runtime"
)

func (h *containerHost) HasServerContainers(ctx context.Context, serverID string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	name := "campfire-" + serverID

	if h.containers[name] != nil || h.containers[name+"-install"] != nil {
		return true, nil
	}

	// ConfirmServerAbsent treats this as proof that retirement is complete.
	return false, syncDir(h.path("containers"))
}

func (h *containerHost) ListOwnedContainers(ctx context.Context) ([]spark.InventoryContainer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	rows := make([]spark.InventoryContainer, 0, len(h.containers))
	for _, c := range h.containers {
		rows = append(rows, spark.InventoryContainer{ID: c.ID, Name: c.Name, State: c.Status})
	}

	return rows, nil
}

func (h *containerHost) ContainerImageID(ctx context.Context, key string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	c := h.find(key)
	if c == nil {
		return "", spark.ErrContainerNotFound
	}

	return c.Image, nil
}

func (h *containerHost) LegacyContainerImage(ctx context.Context, name, configured string) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	c := h.find(name)
	if c == nil {
		return "", "", spark.ErrContainerNotFound
	}

	base := imageID(configured)
	for id := range imageCandidates(base, configured) {
		if c.Image != id {
			continue
		}

		// Keep the process pinned to its original bytes. Future simulated
		// updates from this container must stage against the shared tag.
		if id != base && c.ImageTag != base {
			if _, err := h.resolveTag(base, configured); err != nil {
				return "", "", err
			}

			next := *c
			next.ImageTag = base

			err := h.save(&next)
			if err == nil || errors.Is(err, agentidentity.ErrUnsyncedReplacement) {
				c.ImageTag = base
			}

			if err != nil {
				return "", "", err
			}
		}

		return configured, id, nil
	}

	// A pending configuration change must not relabel an unrelated pin.
	return c.Image, c.Image, nil
}

func imageID(ref string) string     { return imageHash(spark.ImageKey(ref)) }
func imageHash(value string) string { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(value))) }

func validImageID(id string) bool {
	digest, ok := strings.CutPrefix(id, "sha256:")
	return ok && len(digest) == 64 && strings.Trim(digest, "0123456789abcdef") == ""
}

// The original simulator hashed the literal reference and stored no name.
// Try the canonical file first, then the configured spelling and other
// equivalent spellings, even when Spark supplies an already normalized key.
func imageCandidates(base, ref string) iter.Seq[string] {
	return func(yield func(string) bool) {
		if !yield(base) {
			return
		}

		key := spark.ImageKey(ref)
		if ref != key && !yield(imageHash(ref)) {
			return
		}

		name := strings.TrimPrefix(key, "docker.io/")
		for _, prefix := range [...]string{"", "library/", "docker.io/", "docker.io/library/", "index.docker.io/", "index.docker.io/library/"} {
			alias := prefix + name
			if spark.ImageKey(alias) != key {
				continue
			}

			if alias != key && alias != ref && !yield(imageHash(alias)) {
				return
			}

			if short, ok := strings.CutSuffix(alias, ":latest"); ok && short != ref && !yield(imageHash(short)) {
				return
			}
		}
	}
}

type imageTag struct {
	ID       string
	Outdated bool
}

func (h *containerHost) loadTag(base string) (imageTag, error) {
	data, err := os.ReadFile(h.path("images", base+".tag"))
	if errors.Is(err, os.ErrNotExist) {
		return imageTag{}, nil
	}

	if err != nil {
		return imageTag{}, err
	}

	var tag imageTag
	if err := json.Unmarshal(data, &tag); err != nil {
		return imageTag{}, err
	}

	if !validImageID(tag.ID) {
		return imageTag{}, errors.New("invalid development image tag")
	}

	return tag, nil
}

func (h *containerHost) saveTag(base string, tag imageTag) error {
	data, err := json.Marshal(tag)
	if err != nil {
		return err
	}

	return agentidentity.WritePrivate(h.path("images", base+".tag"), data)
}

// A recorded tag remains authoritative even after pruning its target. Never
// fall back to a different legacy alias just because its file still exists.
func (h *containerHost) resolveTag(base, ref string) (imageTag, error) {
	tag, err := h.loadTag(base)
	if err != nil || tag.ID != "" {
		return tag, err
	}

	for id := range imageCandidates(base, ref) {
		if _, err := os.Stat(h.path("images", id)); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return imageTag{}, err
		}

		tag.ID = id

		return tag, h.saveTag(base, tag)
	}

	return imageTag{ID: base}, nil
}

func (h *containerHost) stageRuntimeUpdate(c *hostContainer) error {
	base := c.ImageTag
	if base == "" {
		base = c.Image
	}

	if !validImageID(base) {
		return errors.New("invalid image ID")
	}

	tag, err := h.loadTag(base)
	if err != nil {
		return err
	}

	if tag.ID == "" {
		tag.ID = base
	}

	tag.Outdated = true

	return h.saveTag(base, tag)
}

func (h *containerHost) RegistryImage(ctx context.Context, ref string) (spark.RegistryImage, error) {
	if err := ctx.Err(); err != nil {
		return spark.RegistryImage{}, err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	tag, err := h.resolveTag(imageID(ref), ref)
	if err != nil {
		return spark.RegistryImage{}, err
	}

	if tag.Outdated {
		tag.ID = imageHash(tag.ID + "/next")
	}

	return spark.RegistryImage{ID: tag.ID}, nil
}

func (h *containerHost) cacheImage(ref string) (string, error) {
	base := imageID(ref)

	tag, err := h.resolveTag(base, ref)
	if err != nil {
		return "", err
	}

	if tag.Outdated {
		tag.ID = imageHash(tag.ID + "/next")
	}

	if err := os.WriteFile(h.path("images", tag.ID), nil, 0600); err != nil {
		return "", err
	}

	if tag.Outdated {
		tag.Outdated = false
		if err := h.saveTag(base, tag); err != nil {
			return "", err
		}
	}

	return tag.ID, nil
}

func (h *containerHost) LookupImage(ctx context.Context, ref string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	id := ref
	if !validImageID(ref) {
		tag, err := h.resolveTag(imageID(ref), ref)
		if err != nil {
			return "", false, err
		}

		id = tag.ID
	}

	_, err := os.Stat(h.path("images", id))
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}

	if err != nil {
		return "", false, err
	}

	return id, true, nil
}

func (h *containerHost) imageInUseLocked(id string) bool {
	for _, c := range h.containers {
		if c.Image == id {
			return true
		}
	}

	return false
}

func (h *containerHost) ImageInUse(ctx context.Context, id string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	return h.imageInUseLocked(id), nil
}

func (h *containerHost) RemoveImage(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if !validImageID(id) {
		return errors.New("invalid image ID")
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if h.imageInUseLocked(id) {
		return errors.New("image still referenced")
	}

	return os.Remove(h.path("images", id))
}

// Development game directories are bind mounts, not host-managed volumes.
func (*containerHost) ListOwnedVolumes(ctx context.Context) ([]string, error) {
	return nil, ctx.Err()
}

func (*containerHost) VolumeInUse(ctx context.Context, _ string) (bool, error) {
	return false, ctx.Err()
}

func (*containerHost) RemoveVolume(ctx context.Context, _ string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	return os.ErrNotExist
}
