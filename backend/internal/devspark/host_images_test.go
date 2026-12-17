//go:build !production

package devspark

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"campfire/internal/shared/model"
	spark "campfire/internal/spark/runtime"
)

func cachedImage(t *testing.T, h *containerHost, ref string) string {
	t.Helper()

	id, found, err := h.LookupImage(t.Context(), ref)
	if err != nil || !found || id == "" {
		t.Fatalf("lookup %q: id=%q found=%v err=%v", ref, id, found, err)
	}

	return id
}

func TestLegacyImageWithoutContainerStaysPinnedAcrossPeerPull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		dir := t.TempDir()

		h, err := newContainerHost(dir, Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer h.close()

		d := deployment("spark", "stopped")
		d.Configuration.Image = "alpine"

		old := imageHash("alpine")
		if err := os.WriteFile(h.path("images", old), nil, 0600); err != nil {
			t.Fatal(err)
		}

		if err := os.MkdirAll(h.volume(d.ServerID), 0700); err != nil {
			t.Fatal(err)
		}

		root := filepath.Join(dir, "runtime")

		status := model.RuntimeStatus{ServerID: d.ServerID, State: model.RuntimeStateStopped}
		if err := spark.ImportState(root, status, true, model.ContainerRevision(d), spark.ImportedLogWindow{}); err != nil {
			t.Fatal(err)
		}

		m := spark.NewWithHost(ctx, root, spark.Host{Containers: h})
		defer m.Close()

		if err := m.RestoreRuntimeImage(d); err != nil {
			t.Fatal(err)
		}

		peer := deployment("spark", "peer")

		peer.Configuration.Image = "docker.io/library/alpine:latest"
		if err := h.CreateGame(ctx, spark.GameContainerSpec{Deployment: peer}); err != nil {
			t.Fatal(err)
		}

		if err := h.StartContainer(ctx, "campfire-peer"); err != nil {
			t.Fatal(err)
		}

		if err := h.Input(ctx, "campfire-peer", "mock-runtime outdated"); err != nil {
			t.Fatal(err)
		}

		if err := h.PullImage(ctx, "alpine:latest", io.Discard); err != nil {
			t.Fatal(err)
		}

		if got := cachedImage(t, h, d.Configuration.Image); got == old {
			t.Fatal("peer pull did not move the shared tag")
		}

		if err := h.RemoveContainer(ctx, "campfire-peer", true); err != nil {
			t.Fatal(err)
		}

		if _, err := m.Prune(ctx); err != nil {
			t.Fatal(err)
		}

		if _, err := m.Execute(ctx, d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionStart, OperationID: "start"}); err != nil {
			t.Fatal(err)
		}

		synctest.Wait()

		if got, err := h.ContainerImageID(ctx, "campfire-stopped"); err != nil || got != old {
			t.Fatalf("start after peer pull and prune used %q, %v; want %q", got, err, old)
		}
	})
}

func TestLegacyRunningImageUpdatesSharedTagAfterReconnect(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()

	const name = "campfire-game"

	d := deployment("spark", "game")
	d.Configuration.Image = "library/alpine"

	const raw = "index.docker.io/library/alpine:latest"

	old := imageHash(raw)

	open := func() *containerHost {
		t.Helper()

		h, err := newContainerHost(dir, Options{})
		if err != nil {
			t.Fatal(err)
		}

		return h
	}

	h := open()
	c := h.newGameContainer(name, d)

	c.Image, c.Status = old, "running"
	if err := h.save(c); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(h.path("images", old), nil, 0600); err != nil {
		t.Fatal(err)
	}

	h.close()

	h = open()
	if ref, id, err := h.LegacyContainerImage(ctx, name, "vendor/alpine"); err != nil || ref != old || id != old {
		t.Fatalf("unrelated configuration relabeled the process: %q, %q, %v", ref, id, err)
	}

	if ref, id, err := h.LegacyContainerImage(ctx, name, d.Configuration.Image); err != nil || ref != d.Configuration.Image || id != old {
		t.Fatalf("legacy process image: %q, %q, %v", ref, id, err)
	}

	h.close()

	h = open()
	defer h.close()

	if remote, err := h.RegistryImage(ctx, "alpine:latest"); err != nil || remote.ID != old {
		t.Fatalf("migration invented a registry update: %+v, %v", remote, err)
	}

	if err := h.Input(ctx, name, "mock-runtime outdated"); err != nil {
		t.Fatal(err)
	}

	remote, err := h.RegistryImage(ctx, "docker.io/alpine")
	if err != nil || remote.ID == old || cachedImage(t, h, raw) != old {
		t.Fatalf("staged update: %+v, %v", remote, err)
	}

	if err := h.PullImage(ctx, "alpine", io.Discard); err != nil {
		t.Fatal(err)
	}

	if got := cachedImage(t, h, raw); got != remote.ID {
		t.Fatalf("alias still points at %q after pull; want %q", got, remote.ID)
	}

	if got, err := h.ContainerImageID(ctx, c.ID); err != nil || got != old {
		t.Fatalf("running image changed: %q, %v", got, err)
	}

	if err := h.RemoveImage(ctx, old); err == nil {
		t.Fatal("removed a running process's image")
	}

	if err := h.RemoveImage(ctx, remote.ID); err != nil {
		t.Fatal(err)
	}

	if got, found, err := h.LookupImage(ctx, raw); err != nil || found {
		t.Fatalf("pruning resurrected legacy tag: %q, %v, %v", got, found, err)
	}

	if err := h.RemoveContainer(ctx, name, true); err != nil {
		t.Fatal(err)
	}

	if err := h.RemoveImage(ctx, old); err != nil {
		t.Fatal(err)
	}
}

func TestRuntimeImageTagMovesOnlyOnPullAndKeepsContainerPins(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	d := deployment("spark", "original")
	ref := d.Configuration.Image
	row := newRecord("spark", d)
	row.State = model.RuntimeStateRunning

	if err := seedHost(dir, row, nil); err != nil {
		t.Fatal(err)
	}

	open := func() *containerHost {
		t.Helper()

		h, err := newContainerHost(dir, Options{})
		if err != nil {
			t.Fatal(err)
		}

		return h
	}

	h := open()
	defer func() { h.close() }()

	original, err := h.InspectProcess(ctx, "campfire-original")
	if err != nil {
		t.Fatal(err)
	}

	old := cachedImage(t, h, ref)
	if err := h.Input(ctx, "campfire-original", "mock-runtime outdated"); err != nil {
		t.Fatal(err)
	}

	h.close()

	h = open()
	if id := cachedImage(t, h, ref); id != old {
		t.Fatalf("staging replaced local tag before pull: %q -> %q", old, id)
	}

	pull := func() string {
		t.Helper()

		if err := h.PullImage(ctx, ref, io.Discard); err != nil {
			t.Fatal(err)
		}

		return cachedImage(t, h, ref)
	}

	updated := pull()
	if updated == old || cachedImage(t, h, old) != old || cachedImage(t, h, updated) != updated {
		t.Fatalf("old and new versions not independently available: %q -> %q", old, updated)
	}

	if err := h.CreateGame(ctx, spark.GameContainerSpec{Deployment: deployment("spark", "latest")}); err != nil {
		t.Fatal(err)
	}

	if err := h.StartContainer(ctx, "campfire-latest"); err != nil {
		t.Fatal(err)
	}

	if err := h.CreateGame(ctx, spark.GameContainerSpec{Deployment: deployment("spark", "rollback"), ImageID: old}); err != nil {
		t.Fatal(err)
	}

	h.close()

	h = open()
	if id := cachedImage(t, h, ref); id != updated || pull() != updated {
		t.Fatalf("reconnect or repeat pull changed the tag from %q", updated)
	}

	if err := h.Input(ctx, "campfire-latest", "mock-runtime outdated"); err != nil {
		t.Fatal(err)
	}

	if next := pull(); next == updated || next == old {
		t.Fatalf("staging from an upgraded container did not advance the original tag: %q", next)
	}

	for key, want := range map[string]string{"campfire-original": old, original.ID: old, "campfire-rollback": old, "campfire-latest": updated} {
		if got, err := h.ContainerImageID(ctx, key); err != nil || got != want {
			t.Fatalf("container %q image = %q, %v; want %q", key, got, err, want)
		}
	}

	if after, err := h.InspectProcess(ctx, original.ID); err != nil || !after.Running || !after.StartedAt.Equal(original.StartedAt) {
		t.Fatalf("another server's pull interrupted the original process: %+v, %v", after, err)
	}
}

func TestRemovedRuntimeImageDoesNotFallBackToOlderVersion(t *testing.T) {
	ctx := t.Context()
	d := deployment("spark", "game")
	h := runningGameHost(t, d, Options{})
	ref := d.Configuration.Image

	if err := h.Input(ctx, "campfire-game", "mock-runtime outdated"); err != nil {
		t.Fatal(err)
	}

	if err := h.PullImage(ctx, ref, io.Discard); err != nil {
		t.Fatal(err)
	}

	removed := cachedImage(t, h, ref)
	if err := h.RemoveImage(ctx, removed); err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{removed, ref} {
		if _, found, err := h.LookupImage(ctx, key); err != nil || found {
			t.Fatalf("removed image %q: found=%v, err=%v", key, found, err)
		}
	}

	for _, id := range []string{"", removed} {
		spec := spark.GameContainerSpec{Deployment: deployment("spark", "new"), ImageID: id}
		if err := h.CreateGame(ctx, spec); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("creation without cached image %q: %v", id, err)
		}
	}

	if err := h.PullImage(ctx, ref, io.Discard); err != nil {
		t.Fatal(err)
	}

	if got := cachedImage(t, h, ref); got != removed {
		t.Fatalf("pull after pruning changed version from %q to %q", removed, got)
	}
}
