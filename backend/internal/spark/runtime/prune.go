package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
)

var dockerImageID = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// rememberImage records provenance rather than treating every host image as ours.
// Keep earlier IDs when tags change so unused versions can be reclaimed later.
func (m *Manager) rememberImage(serverID, image string, e *entry) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	id, found, err := m.containers().LookupImage(ctx, image)
	if err != nil || !found || !dockerImageID.MatchString(id) {
		return
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if !slices.Contains(e.Images, id) {
		e.Images = append(e.Images, id)
		if err := m.persist(serverID, e); err != nil {
			slog.Warn("Could not save Campfire image inventory", "server", serverID, "error", err)
		}
	}
}

// Prune removes only resources attributable to Campfire. Bind-mounted game data
// and backups are never traversed or removed. Current stopped containers remain.
func (m *Manager) Prune(ctx context.Context) (model.PruneResult, error) {
	result := model.PruneResult{}
	if !m.maintenance.TryLock() {
		return result, errors.New("wait for active server operations to finish before pruning")
	}
	defer m.maintenance.Unlock()

	m.mu.Lock()
	unresolved := len(m.unresolvedImages) != 0
	m.mu.Unlock()

	if unresolved {
		return result, errImageMigration
	}

	images := make(map[string]bool)
	selected := make(map[string]bool)
	deleted := make(map[string]bool)

	dirs, err := os.ReadDir(m.Directory)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return result, errors.New("could not read Campfire resource inventory")
	}

	for _, dir := range dirs {
		if !dir.IsDir() || !utils.IsValidResourceID(dir.Name()) {
			continue
		}

		data, err := os.ReadFile(filepath.Join(m.root(dir.Name()), "state.json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}

		var saved entry
		if err != nil || json.Unmarshal(data, &saved) != nil {
			return result, errors.New("could not read Campfire resource inventory")
		}

		deleted[dir.Name()] = saved.Status.State == model.RuntimeStateDeleted
		if saved.Installed || saved.UpdateIncomplete {
			selected[saved.RuntimeImageID] = true
			if saved.PendingRuntimeUpdate != nil {
				selected[saved.PendingRuntimeUpdate.ImageID] = true
			}
		}

		for _, id := range saved.Images {
			if dockerImageID.MatchString(id) {
				images[id] = true
			}
		}
	}

	host := m.containers()

	containers, err := host.ListOwnedContainers(ctx)
	if err != nil {
		return result, errors.New("could not list Campfire containers")
	}

	for _, row := range containers {
		if !utils.IsValidResourceID(row.ID) {
			return result, errors.New("invalid Docker container inventory")
		}

		image, err := host.ContainerImageID(ctx, row.ID)
		if err != nil {
			return result, errors.New("could not inspect a Campfire container")
		}

		if dockerImageID.MatchString(image) {
			images[image] = true
		}

		serverID := strings.TrimPrefix(row.Name, "campfire-")

		removable := strings.HasSuffix(serverID, "-install") || deleted[serverID]
		if !removable || (row.State != "exited" && row.State != "dead" && row.State != "created") {
			continue
		}

		if err := host.RemoveContainer(ctx, row.ID, false); err != nil {
			return result, errors.New("could not remove an unused Campfire container; cleanup may be partially complete")
		}

		result.Containers++
	}

	for id := range images {
		if selected[id] {
			continue
		}

		used, err := host.ImageInUse(ctx, id)
		if err != nil {
			return result, errors.New("could not check Docker image references")
		}

		if used {
			continue
		}

		if err := host.RemoveImage(ctx, id); err == nil {
			result.Images++
		}
	}

	volumes, err := host.ListOwnedVolumes(ctx)
	if err != nil {
		return result, errors.New("could not list Campfire volumes")
	}

	for _, volume := range volumes {
		if !utils.IsValidResourceID(volume) {
			return result, errors.New("invalid Docker volume inventory")
		}

		used, err := host.VolumeInUse(ctx, volume)
		if err != nil {
			return result, errors.New("could not check Docker volume references")
		}

		if !used {
			if err := host.RemoveVolume(ctx, volume); err != nil {
				return result, errors.New("could not remove an unused Campfire volume; cleanup may be partially complete")
			}

			result.Volumes++
		}
	}

	return result, ctx.Err()
}
