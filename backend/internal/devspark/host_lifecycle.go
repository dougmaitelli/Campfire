//go:build !production

package devspark

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"campfire/internal/shared/utils"
	spark "campfire/internal/spark/runtime"
)

func (h *containerHost) CreateGame(ctx context.Context, spec spark.GameContainerSpec) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	d := spec.Deployment
	if !utils.IsValidResourceID(d.ServerID) {
		return errors.New("invalid development container identity")
	}

	c := h.newGameContainer("campfire-"+d.ServerID, d)
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.containers[c.Name] != nil {
		return errors.New("container already exists")
	}

	id := spec.ImageID
	if id == "" {
		tag, err := h.resolveTag(c.Image, d.Configuration.Image)
		if err != nil {
			return err
		}

		id = tag.ID
	} else if !validImageID(id) {
		return errors.New("invalid image ID")
	}

	c.pinImage(id)

	if _, err := os.Stat(h.path("images", c.Image)); err != nil {
		return fmt.Errorf("create container without pulling: %w", err)
	}

	return h.registerLocked(c)
}

func (h *containerHost) StopContainer(ctx context.Context, stop spark.ContainerStop) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if stop.Installer {
		// A stop can interrupt preparation before the installer has been created.
		if h.consumeHold != nil {
			h.consumeHold(stop.ServerID)
		}
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return context.Canceled
	}

	c := h.containers[stop.Name()]
	if c == nil {
		h.mu.Unlock()
		return spark.ErrContainerNotFound
	}

	if !stop.Installer && stop.Signal != "SIGKILL" && c.Status == "running" && h.opts.PowerInterval > 0 {
		run := c.currentRun()
		c.managedStops++
		deadline := time.Now().Add(h.opts.PowerInterval)
		h.mu.Unlock()

		return h.delayExit(ctx, c, run, managedStop, deadline)
	}

	defer h.mu.Unlock()

	return h.exit(c, managedStop)
}

func (h *containerHost) RemoveContainer(ctx context.Context, key string, force bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	c := h.find(key)
	if c != nil {
		if !force && c.Status != "created" && c.Status != "exited" && c.Status != "dead" {
			return errors.New("cannot remove an active container")
		}

		if err := os.Remove(h.path("containers", c.Name+".json")); err != nil {
			return err
		}

		delete(h.containers, c.Name)
		c.endRun()
		c.Status = "removed"
		c.notify()
	}

	// Cleanup accepts "not found" as success. A retry after a failed sync
	// must make the previous unlink durable before it can return that answer.
	if err := syncDir(h.path("containers")); err != nil {
		return err
	}

	if c == nil {
		return spark.ErrContainerNotFound
	}

	return nil
}

func (h *containerHost) ContainerStatus(ctx context.Context, key string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	c := h.find(key)
	if c == nil {
		return "", spark.ErrContainerNotFound
	}

	return c.Status, nil
}

func (h *containerHost) RestartPolicy(ctx context.Context, name string) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	c := h.find(name)
	if c == nil {
		return "", "", spark.ErrContainerNotFound
	}

	return c.ID, c.Policy, nil
}

func (h *containerHost) SetRestartPolicy(ctx context.Context, key, policy string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	c := h.find(key)
	if c == nil {
		return spark.ErrContainerNotFound
	}

	next := *c
	next.Policy = policy

	return h.commitLocked(c, &next)
}

func (h *containerHost) PullImage(ctx context.Context, image string, progress io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	h.mu.Lock()
	_, err := h.cacheImage(image)
	h.mu.Unlock()

	if err != nil {
		return err
	}

	_, err = io.WriteString(progress, "[development] Image available locally.\n")

	return err
}

func (*containerHost) PublicSteamBuild(ctx context.Context, _ uint32) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	return mockSteamPublicBuild, nil
}
