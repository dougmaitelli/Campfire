//go:build !production

package devspark

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"campfire/internal/devfixture"
	"campfire/internal/shared/agentidentity"
	"campfire/internal/shared/gamepath"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
	spark "campfire/internal/spark/runtime"
)

func (h *containerHost) volume(id string) string { return filepath.Join(h.dir, "runtime", id, "data") }
func (h *containerHost) RunInstaller(ctx context.Context, spec spark.InstallerContainerSpec) (string, error) {
	d := spec.Deployment
	if !utils.IsValidResourceID(d.ServerID) {
		return "", errors.New("invalid development container identity")
	}

	if d.Ember.Installer == nil {
		return "", errors.New("development installer has no configuration")
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}

	name := "campfire-" + d.ServerID + "-install"

	held := h.consumeHold != nil && h.consumeHold(d.ServerID)
	h.mu.Lock()
	if err := ctx.Err(); err != nil {
		h.mu.Unlock()
		return "", err
	}

	if h.containers[name] != nil {
		h.mu.Unlock()
		return "", errors.New("container already exists")
	}

	c := newHostContainer(name, d)
	c.Policy = string(model.RestartNever)
	c.Status = "running"
	c.StartedAt = h.opts.Now().UTC()

	id, err := h.cacheImage(spec.Image)
	if err == nil {
		c.Image = id
		err = h.registerLocked(c)
	}

	if err != nil {
		h.mu.Unlock()
		return "", err
	}

	h.mu.Unlock()

	lines := h.opts.InstallLines
	if len(lines) == 0 {
		lines = []string{"Installation complete"}
	}

	run := func() error {
		for j, line := range lines {
			if j != 0 {
				if err := hostDelay(ctx, h.opts.InstallInterval); err != nil {
					return err
				}
			}

			if j == len(lines)-1 {
				if !held {
					break // Publish completion only after all volume writes succeed.
				}

				line = ""
			}

			if held {
				if line != "" {
					line += "\n[installer] "
				}

				line += "Installation paused. Stop or kill the installer to interrupt it."
			}

			h.mu.Lock()
			if c.Status != "running" {
				h.mu.Unlock()
				return context.Canceled
			}

			if err := h.appendOutput(c, "[installer] "+line); err != nil {
				h.mu.Unlock()
				return err
			}

			wake := c.wake
			h.mu.Unlock()

			if held {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-wake:
					return context.Canceled
				}
			}
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		return h.installFiles(ctx, spec.Volume, d)
	}
	err = run()

	h.mu.Lock()
	defer h.mu.Unlock()

	if h.containers[name] == c {
		if err == nil && (ctx.Err() != nil || c.Status != "running") {
			err = context.Canceled
		}

		line := lines[len(lines)-1]
		if err != nil {
			line = "Installation interrupted or failed"
		}

		if exitErr := h.exitWithLog(c, managedStop, "[installer] "+line); err == nil {
			err = exitErr
		}
	}

	return c.Logs, err
}
func (h *containerHost) installFiles(ctx context.Context, volume string, d model.Deployment) error {
	root, err := os.OpenRoot(volume)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	var files map[string]string
	if h.opts.InstalledFiles != nil {
		files = h.opts.InstalledFiles(d.Configuration)
	} else {
		files = mockDeploymentFiles(d)
	}

	for name, data := range files {
		if err := ctx.Err(); err != nil {
			return err
		}

		path := strings.TrimSuffix(name, "/")
		if !fs.ValidPath(path) {
			return errors.New("invalid development installer path")
		}

		dir := filepath.Dir(path)
		if path != name {
			dir = path
		}

		if err := root.MkdirAll(dir, 0700); err != nil {
			if errors.Is(err, syscall.ENOTDIR) || errors.Is(err, fs.ErrExist) {
				continue
			}

			return err
		}

		if name != path {
			continue
		}

		if err := installHostFile(root, path, data); err != nil {
			return err
		}
	}

	if i := d.Ember.Installer; i.IsSteamCMD() {
		return steamManifest(root, i.AppID, mockSteamPublicBuild)
	}

	return nil
}

// Stage on the game volume for atomic publication. Use the same root-level
// regular-file format Spark reclaims after an interrupted upload.
func stageHostFile(root *os.Root, body string) (string, error) {
	tmp := gamepath.UploadStagingPrefix + rand.Text()
	if err := writeHostStage(root, tmp, body); err != nil {
		return "", err
	}

	return tmp, nil
}

func writeHostStage(root *os.Root, tmp, body string) error {
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}

	_, err = f.WriteString(body)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}

	if err != nil {
		_ = root.Remove(tmp)
	}

	return err
}

func installHostFile(root *os.Root, name, body string) error {
	if _, err := root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		return err // preserve existing game and user files
	}

	tmp, err := stageHostFile(root, body)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(tmp) }()

	// Publish complete contents without clobbering a concurrent creator.
	if err := root.Link(tmp, name); !errors.Is(err, fs.ErrExist) {
		return err
	}

	return nil
}

func replaceHostFile(root *os.Root, name, body string) error {
	tmp, err := stageHostFile(root, body)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(tmp) }()

	return root.Rename(tmp, name)
}
func steamManifest(root *os.Root, app uint32, build uint64) error {
	if err := root.MkdirAll("steamapps", 0700); err != nil {
		return err
	}

	return replaceHostFile(root, fmt.Sprintf("steamapps/appmanifest_%d.acf", app), fmt.Sprintf("\"AppState\"\n{\n\"appid\" \"%d\"\n\"buildid\" \"%d\"\n}\n", app, build))
}

const restartExampleEmberID = "mock-restart-ember"
const syncExampleEmberID = "mock-sync-ember"

// A new process emits the same messages as the canned game, but its timestamps
// come from the process clock, not the historical seed transcript.
var liveMinecraftStartup = func() string {
	var output strings.Builder

	for line := range strings.SplitSeq(strings.TrimSuffix(devfixture.ConsoleLogs, "\n"), "\n") {
		_, body, _ := strings.Cut(line, "] ")
		output.WriteString(body)
		output.WriteByte('\n')
	}

	return output.String()
}()

// Capture process behavior at container creation. A subsequent deployment does
// not change the running image's stdout or stdin.
func (h *containerHost) newGameContainer(name string, d model.Deployment) *hostContainer {
	c := newHostContainer(name, d)
	if d.Ember.Stop != "" && !strings.HasPrefix(d.Ember.Stop, "^") {
		c.StopCommand, _ = spark.StopCommand(d)
	}

	if i := d.Ember.Installer; i.IsSteamCMD() {
		c.SteamApp = i.AppID
	}

	text := "[development] Game server started.\n"

	switch {
	case h.opts.StartLogs != nil:
		text = h.opts.StartLogs(d.Configuration)
		c.WriteGameLog = true
	case d.Ember.Installer.IsSteamCMD() && d.Ember.Installer.AppID == 896660:
		text = "[Mock Valheim] World is ready.\n"
	case minecraftFixture(d.Configuration.EmberID):
		text = liveMinecraftStartup
		c.WriteGameLog = true
	}

	if len(text) > limits.LogCaptureBytes {
		text = strings.Clone(text[len(text)-limits.LogCaptureBytes:])
	}

	c.StartOutput = text

	return c
}

func (h *containerHost) StartContainer(ctx context.Context, name string) error {
	if err := hostDelay(ctx, h.opts.PowerInterval); err != nil {
		return err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	if h.closed {
		return context.Canceled
	}

	c := h.containers[name]
	if c == nil {
		return spark.ErrContainerNotFound
	}

	if c.Status == "running" {
		return nil
	}

	return h.startLocked(c)
}

func (h *containerHost) startLocked(c *hostContainer) error {
	// Spark identifies an execution by (container ID, StartedAt). Give its
	// timestamp cursor a disjoint range even on a frozen virtual clock.
	at := h.opts.Now().UTC()
	if last := c.lastRunTime(); !at.After(last) {
		at = last.Add(time.Nanosecond)
	}

	next := *c
	next.Status = "running"
	next.StartedAt, next.LastLogAt = at, at
	next.FinishedAt = time.Time{}
	next.appendLog(next.StartOutput, at)

	err := h.commitLocked(c, &next)
	if c.Status == "running" {
		h.syncGameLog(c, true)
	}

	return err
}

// The console in the inventory is authoritative. Its optional file mirror must
// not modify the previous log until the new start and complete output exist.
func (h *containerHost) syncGameLog(c *hostContainer, publish bool) {
	if c.WriteGameLog {
		if err := mirrorGameLog(h.volume(c.Server), c.StartOutput, publish); err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("Could not update development game log", "container", c.Name, "error", err)
		}
	}
}

// One writer per leased host. The reserved stage is beside latest.log so
// publishing only needs write access to logs/ and never crosses filesystems.
const gameLogStage = gamepath.UploadStagingPrefix + "devspark-game-log"

func mirrorGameLog(directory, output string, publish bool) error {
	volume, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer func() { _ = volume.Close() }()

	logs, err := volume.OpenRoot("logs")
	if err != nil {
		return err
	}
	defer func() { _ = logs.Close() }()

	// Reclaim this host's interrupted write on reopen, or before retry.
	if st, err := logs.Lstat(gameLogStage); err == nil && st.Mode().IsRegular() {
		if err := logs.Remove(gameLogStage); err != nil {
			return err
		}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	if !publish {
		return nil
	}

	const latest = "latest.log"
	if st, err := logs.Lstat(latest); err != nil || !st.Mode().IsRegular() {
		return err // Only mirror to a regular file provisioned by this game.
	}

	if err := writeHostStage(logs, gameLogStage, output); err != nil {
		return err
	}

	defer func() { _ = logs.Remove(gameLogStage) }()

	return logs.Rename(gameLogStage, latest)
}

func (h *containerHost) Input(ctx context.Context, name, command string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return context.Canceled
	}

	c := h.containers[name]
	if c == nil || c.Status != "running" {
		h.mu.Unlock()
		return errors.New("container is not running")
	}

	err := h.inputLocked(c, command)

	var run <-chan struct{}
	if err == nil && c.Status == "running" && h.gameCommand != nil && strings.HasPrefix(command, "mock-game ") {
		run = c.currentRun().done
	}
	h.mu.Unlock()

	if run != nil {
		return h.gameCommand(ctx, c.Server, command, run)
	}

	return err
}

func (h *containerHost) inputLocked(c *hostContainer, command string) error {
	text := command + "\nCommand accepted.\n"
	if strings.TrimSpace(command) == "mock-runtime outdated" {
		if err := h.stageRuntimeUpdate(c); err != nil {
			return err
		}

		text += "[development] Runtime image update available.\n"
	}

	if c.SteamApp != 0 && strings.TrimSpace(command) == "mock-steam outdated" {
		root, err := os.OpenRoot(h.volume(c.Server))
		if err != nil {
			return err
		}
		defer func() { _ = root.Close() }()

		if err := steamManifest(root, c.SteamApp, mockSteamPublicBuild-1); err != nil {
			return err
		}

		text += "[Mock SteamCMD] Simulated an older installed build on this server.\n"
	}

	if c.StopCommand == "" || command != c.StopCommand || c.stopSent {
		return h.appendOutput(c, text)
	}

	// A pending but unarmed shutdown already fired and failed to persist.
	if h.opts.PowerInterval <= 0 || c.hasPendingConsoleExit() {
		return h.exitWithLog(c, gameConsoleExit, text)
	}

	next := *c
	next.PendingConsoleExit = &consoleExit{ContainerID: c.ID, StartedAt: c.StartedAt, Deadline: time.Now().Add(h.opts.PowerInterval).UTC()}
	next.appendLog(text, h.opts.Now())

	err := h.commitLocked(c, &next)
	if err != nil && !errors.Is(err, agentidentity.ErrUnsyncedReplacement) {
		return err
	}

	return errors.Join(err, h.resumeConsoleExitLocked(c))
}

func (h *containerHost) delayExit(ctx context.Context, c *hostContainer, run *hostRun, source exitSource, deadline time.Time) error {
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()

	select {
	case <-ctx.Done():
	case <-run.done:
		return nil
	case <-timer.C:
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if source == managedStop && c.run == run {
		c.managedStops--
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if c.run != run {
		return nil // Already stopped, removed, or retired.
	}

	if source == gameConsoleExit {
		// This timer is spent. Leave stdin able to request shutdown again
		// if persisting the exit fails before the rename.
		c.stopSent = false
	}

	return h.exit(c, source)
}

// Only the canned Minecraft transcript already has display timestamps. Real
// console text (including commands beginning with a bracketed time) is opaque.
func fixtureLine(line string, at time.Time) (string, time.Time) {
	clock, body, _ := strings.Cut(line, "] ")

	t, err := time.Parse("15:04:05", strings.TrimPrefix(clock, "["))
	if err != nil {
		return line, at
	}

	stamp := time.Date(at.Year(), at.Month(), at.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
	if stamp.Before(at) {
		stamp = stamp.AddDate(0, 0, 1)
	}

	return body, stamp
}

// The old simulator retained the canned prefix across restarts. Its clock-only
// lines must end before the first dated suffix, not on the next day after the
// latest start. Without a dated suffix, the start is our last known boundary.
func importedFixtureDay(suffix string, boundary time.Time) time.Time {
	for line := range strings.SplitSeq(suffix, "\n") {
		stamp, _, ok := strings.Cut(line, " ")
		if ok {
			if t, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
				boundary = t.UTC()
				break
			}
		}
	}

	day := boundary.Truncate(24 * time.Hour)
	prefix := strings.TrimSuffix(devfixture.ConsoleLogs, "\n")

	_, end := fixtureLine(prefix[strings.LastIndexByte(prefix, '\n')+1:], day)
	if end.After(boundary) {
		day = day.AddDate(0, 0, -1)
	}

	return day
}

// seedHost imports the container-side portion of a legacy row into a private
// staging node; runtime state and the game volume are imported separately.
func seedHost(dir string, r runtimeRecord, history *spark.ImportedLogWindow) error {
	if r.State != model.RuntimeStateRunning && r.State != model.RuntimeStateStopped && r.State != model.RuntimeStateStopping {
		return nil
	}

	if !utils.IsValidResourceID(r.ServerID) || r.Deployment.ServerID != r.ServerID {
		return errors.New("invalid legacy container identity")
	}

	h := containerHost{dir: dir}
	for _, sub := range []string{"containers", "images"} {
		if err := os.MkdirAll(h.path(sub), 0700); err != nil {
			return err
		}
	}

	id, err := h.cacheImage(r.Deployment.Configuration.Image)
	if err != nil {
		return err
	}

	if r.ContainerAbsent {
		return nil
	}

	c := h.importedGameContainer(r, history)
	c.pinImage(id)

	return h.save(c)
}

func (h *containerHost) importedGameContainer(r runtimeRecord, history *spark.ImportedLogWindow) *hostContainer {
	d := model.Deployment(r.Deployment)
	if r.ActiveResources != nil {
		d.Configuration.CPULimit = r.ActiveResources.CPULimit
		d.Configuration.MemoryMB = r.ActiveResources.MemoryMB

		d.Configuration.Ports = r.ActiveResources.Ports
		if r.ActiveResources.DiskMB != nil {
			d.Configuration.DiskMB = *r.ActiveResources.DiskMB
		}
	}

	c := h.newGameContainer("campfire-"+r.ServerID, d)
	if history != nil && history.Process.ID != "" {
		c.ID = history.Process.ID // second placement of the same frozen game
	}

	c.Status = "exited"
	if r.StartedAt != 0 {
		c.StartedAt = time.Unix(r.StartedAt, 0).UTC()
	}

	if r.StoppedAt != 0 {
		c.FinishedAt = time.Unix(r.StoppedAt, 0).UTC()
	}

	if r.State == model.RuntimeStateRunning || r.State == model.RuntimeStateStopping {
		c.Status = "running"
		if c.StartedAt.IsZero() {
			c.StartedAt = time.Now().UTC()
		}
	}

	if r.ConsolePhase != model.LogInstallation {
		at := c.StartedAt
		if at.IsZero() {
			at = time.Now().UTC()
		}

		suffix, fixture := strings.CutPrefix(r.Logs, devfixture.ConsoleLogs)
		if history != nil && fixture {
			at = importedFixtureDay(suffix, at)
		}

		cursor := r.LogCursor
		if cursor > len(r.Logs) {
			cursor = 0 // legacy rotation invalidated this offset
		}

		offset := 0

		for raw := range strings.SplitAfterSeq(r.Logs, "\n") {
			line := strings.TrimSuffix(raw, "\n")
			if fixture && offset < len(devfixture.ConsoleLogs) {
				line, at = fixtureLine(line, at)
			} else if stamp, body, ok := strings.Cut(line, " "); ok {
				if t, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
					at = t
					line = body
				}
			}

			offset += len(raw)
			if history != nil && offset > cursor && !history.ObservedThrough.IsZero() && c.LastLogAt.Equal(history.ObservedThrough) {
				// Repeated and future timestamps must not hide unread lines.
				c.LastLogAt = c.LastLogAt.Add(time.Nanosecond)
			}

			c.appendLog(line, at)

			if history != nil && offset <= cursor {
				history.ObservedThrough = c.LastLogAt
			}
		}

		if history != nil && !c.LastLogAt.IsZero() {
			c.LastLogAt = c.LastLogAt.Add(time.Nanosecond)
		}
	}

	if history != nil {
		history.Process = spark.ProcessState{ID: c.ID, StartedAt: c.StartedAt}
		history.Definition = d.Ember
		history.Ready = c.Status == "running"
	}

	return c
}
