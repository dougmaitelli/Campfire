package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// InventoryHost exposes only Campfire-owned listings, but reference checks must
// include every container, including stopped and non-Campfire containers.
type InventoryHost interface {
	HasServerContainers(ctx context.Context, serverID string) (bool, error)
	ListOwnedContainers(ctx context.Context) ([]InventoryContainer, error)
	ContainerImageID(ctx context.Context, containerID string) (string, error)
	LegacyContainerImage(ctx context.Context, name, configured string) (ref, id string, err error)
	LookupImage(ctx context.Context, ref string) (id string, found bool, err error)
	ImageInUse(ctx context.Context, id string) (bool, error)
	RemoveImage(ctx context.Context, id string) error
	ListOwnedVolumes(ctx context.Context) ([]string, error)
	VolumeInUse(ctx context.Context, volume string) (bool, error)
	RemoveVolume(ctx context.Context, volume string) error
}

// InventoryContainer identifies a managed container and its state during pruning.
type InventoryContainer struct {
	ID, Name, State string
}

func (h dockerHost) hasContainers(ctx context.Context, filter string) (bool, error) {
	out, err := h.Run(ctx, nil, "container", "ls", "--all", "--quiet", "--filter", filter)
	return strings.TrimSpace(out) != "", err
}

func (h dockerHost) HasServerContainers(ctx context.Context, serverID string) (bool, error) {
	// A combined Docker label and name filter is an AND, not an OR. Neither
	// losing a label nor renaming a container is sufficient proof of absence.
	if found, err := h.hasContainers(ctx, "label=campfire.server="+serverID); found || err != nil {
		return found, err
	}

	return h.hasContainers(ctx, "name=^/"+container(serverID)+"(-install)?$")
}

func (h dockerHost) ListOwnedContainers(ctx context.Context) ([]InventoryContainer, error) {
	out, err := h.Run(ctx, nil, "container", "ls", "--all", "--filter", "label=campfire.server", "--format", `{{json .}}`)
	if err != nil {
		return nil, err
	}

	var rows []InventoryContainer

	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}

		var row struct{ ID, Names, State string }
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return nil, errors.New("invalid Docker container inventory")
		}

		rows = append(rows, InventoryContainer{ID: row.ID, Name: row.Names, State: row.State})
	}

	return rows, nil
}

func (h dockerHost) ContainerImageID(ctx context.Context, containerID string) (string, error) {
	// Inspect only the image field: container environments may hold secrets.
	out, err := h.Run(ctx, nil, "inspect", "--format", "{{.Image}}", containerID)
	return strings.TrimSpace(out), classifyContainerError(out, err)
}

// Inspect both fields atomically. The staged deployment may already name
// another image, and the old mutable tag need no longer exist.
func (h dockerHost) LegacyContainerImage(ctx context.Context, name, _ string) (string, string, error) {
	out, err := h.Run(ctx, nil, "inspect", "--type", "container", "--format", "{{.Image}} {{.Config.Image}}", name)
	if err != nil {
		return "", "", classifyContainerError(out, err)
	}

	id, ref, _ := strings.Cut(strings.TrimSpace(out), " ")

	return ref, id, nil
}

func (h dockerHost) LookupImage(ctx context.Context, ref string) (string, bool, error) {
	out, err := h.Run(ctx, nil, "image", "inspect", "--format", "{{.Id}}", ref)
	if err != nil {
		msg := strings.ToLower(out)
		if strings.Contains(msg, "no such image") || strings.Contains(msg, "no such object") {
			return "", false, nil
		}

		return "", false, err
	}

	return strings.TrimSpace(out), true, nil
}

func (h dockerHost) ImageInUse(ctx context.Context, id string) (bool, error) {
	return h.hasContainers(ctx, "ancestor="+id)
}

func (h dockerHost) RemoveImage(ctx context.Context, id string) error {
	// No force: Docker protects racing users and images with shared tags.
	_, err := h.Run(ctx, nil, "image", "rm", "--no-prune", id)
	return err
}

func (h dockerHost) ListOwnedVolumes(ctx context.Context) ([]string, error) {
	out, err := h.Run(ctx, nil, "volume", "ls", "--quiet", "--filter", "label=campfire.server")
	if err != nil {
		return nil, err
	}

	return strings.Fields(out), nil
}

func (h dockerHost) VolumeInUse(ctx context.Context, volume string) (bool, error) {
	return h.hasContainers(ctx, "volume="+volume)
}

func (h dockerHost) RemoveVolume(ctx context.Context, volume string) error {
	_, err := h.Run(ctx, nil, "volume", "rm", volume)
	return err
}
