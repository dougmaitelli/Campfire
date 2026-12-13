//go:build !production

package devspark

import (
	"context"
	"errors"
	"os"
	"strings"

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

func (h *containerHost) ContainerImageID(ctx context.Context, containerID string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	c := h.find(containerID)
	if c == nil {
		return "", spark.ErrContainerNotFound
	}

	return c.Image, nil
}

func (h *containerHost) LookupImage(ctx context.Context, ref string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}

	id := imageID(ref)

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

	digest, ok := strings.CutPrefix(id, "sha256:")
	if !ok || len(digest) != 64 || strings.Trim(digest, "0123456789abcdef") != "" {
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
