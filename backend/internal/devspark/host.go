//go:build !production

package devspark

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"campfire/internal/shared/agentidentity"
	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
	spark "campfire/internal/spark/runtime"
)

// Each node owns a small simulated Docker inventory, separate from Spark's
// state and game files. Never interpret an Ember script, shell or entrypoint.
type containerHost struct {
	dir         string
	opts        Options
	consumeHold func(string) bool
	gameCommand func(context.Context, string, string, <-chan struct{}) error
	mu          sync.Mutex
	containers  map[string]*hostContainer
	events      []spark.ContainerEvent
	eventEnd    int64
	eventWake   chan struct{}
	closed      bool
	stops       sync.WaitGroup
}
type hostContainer struct {
	hostProcessState
	ID, Name, Server, Image  string
	MemoryMB                 int64
	CPULimit                 float64
	StartOutput, StopCommand string
	WriteGameLog             bool
	SteamApp                 uint32
	wake                     chan struct{}
	run, previous            *hostRun
	stopSent                 bool
	managedStops             int
}

// The mutable part of the inventory record. Publishing a snapshot never
// replaces a run handle, a wake channel, or a container's immutable identity.
type hostProcessState struct {
	Status, Policy                   string
	StartedAt, FinishedAt, LastLogAt time.Time
	Logs                             string
	End                              int64
	PendingConsoleExit               *consoleExit `json:",omitempty"`
}

// Stdin delivery and the resulting shutdown deadline are one inventory write.
// The deadline uses the timer's wall clock, not the synthetic process/log clock.
type consoleExit struct {
	ContainerID         string
	StartedAt, Deadline time.Time
}

func (c *hostContainer) hasPendingConsoleExit() bool {
	p := c.PendingConsoleExit
	return p != nil && c.Status == "running" && p.ContainerID == c.ID && p.StartedAt.Equal(c.StartedAt)
}

// Keep the bounded terminal tail immutable for followers draining this run,
// even if a new process has already rotated all of its bytes out of Logs.
type hostRun struct {
	startedAt time.Time
	done      chan struct{}
	logs      string
	end       int64
}

var _ spark.ContainerHost = (*containerHost)(nil)

// The simulated installer and build lookup never execute a host binary.
func (*containerHost) SupportsSteamCMD() bool { return true }

func newContainerHost(dir string, opts Options) (*containerHost, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}

	h := &containerHost{dir: dir, opts: opts, containers: map[string]*hostContainer{}, eventWake: make(chan struct{})}
	for _, sub := range []string{"containers", "images"} {
		if err := os.MkdirAll(h.path(sub), 0700); err != nil {
			return nil, err
		}
	}

	files, err := os.ReadDir(h.path("containers"))
	if err != nil {
		return nil, err
	}

	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}

		data, err := os.ReadFile(h.path("containers", f.Name()))
		if err != nil {
			return nil, err
		}

		var c hostContainer
		if err := json.Unmarshal(data, &c); err != nil {
			return nil, err
		}

		if !utils.IsValidResourceID(c.Server) || c.Name+".json" != f.Name() || (c.Name != "campfire-"+c.Server && c.Name != "campfire-"+c.Server+"-install") {
			return nil, errors.New("invalid development container inventory")
		}

		c.wake = make(chan struct{})
		h.syncGameLog(&c, false)
		h.containers[c.Name] = &c
	}

	h.mu.Lock()
	for _, c := range h.containers {
		if c.hasPendingConsoleExit() {
			if err = h.resumeConsoleExitLocked(c); err != nil {
				break
			}
		}
	}
	h.mu.Unlock()

	if err != nil {
		h.close()
		return nil, err
	}

	return h, nil
}
func (h *containerHost) path(parts ...string) string {
	return filepath.Join(h.dir, "container-host", filepath.Join(parts...))
}
func (c *hostContainer) notify() { close(c.wake); c.wake = make(chan struct{}) }
func (h *containerHost) save(c *hostContainer) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}

	return agentidentity.WritePrivate(h.path("containers", c.Name+".json"), b)
}

// Once renamed, cleanup and reopen must both be able to find the new container.
func (h *containerHost) registerLocked(c *hostContainer) error {
	err := h.save(c)
	if err == nil || errors.Is(err, agentidentity.ErrUnsyncedReplacement) {
		h.containers[c.Name] = c
	}

	return err
}

// Callers prepare next under the inventory lock without touching channels or
// the current run. Once renamed, publish it even if directory sync failed:
// a reconnect would already observe the replacement.
func (h *containerHost) commitLocked(c, next *hostContainer) error {
	err := h.save(next)
	if err != nil && !errors.Is(err, agentidentity.ErrUnsyncedReplacement) {
		return err
	}

	previous := c.Status
	changed := previous != next.Status || c.End != next.End
	c.hostProcessState = next.hostProcessState

	if previous != c.Status {
		switch c.Status {
		case "running":
			h.event(c, "start", c.StartedAt)
		case "exited":
			c.finishRun()
			h.event(c, "die", c.FinishedAt)
		}
	}

	if changed {
		c.notify()
	}

	return err
}

func (h *containerHost) appendOutput(c *hostContainer, text string) error {
	next := *c
	next.appendLog(text, h.opts.Now())

	return h.commitLocked(c, &next)
}

func (h *containerHost) find(key string) *hostContainer {
	if c := h.containers[key]; c != nil {
		return c
	}

	for _, c := range h.containers {
		if c.ID == key {
			return c
		}
	}

	return nil
}
func imageID(image string) string { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(image))) }
func (h *containerHost) cacheImage(image string) error {
	return os.WriteFile(h.path("images", imageID(image)), nil, 0600)
}
func newHostContainer(name string, d model.Deployment) *hostContainer {
	var id [32]byte
	rand.Read(id[:])

	return &hostContainer{
		ID: hex.EncodeToString(id[:]), Name: name, Server: d.ServerID, Image: imageID(d.Configuration.Image),
		MemoryMB: d.Configuration.MemoryMB, CPULimit: d.Configuration.CPULimit, wake: make(chan struct{}),
		hostProcessState: hostProcessState{Status: "created", Policy: string(d.Configuration.RestartPolicy.Effective())},
	}
}
func hostDelay(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}

	t := time.NewTimer(d)
	defer t.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// A delayed signal belongs to this run, not to the next process with its name.
func (c *hostContainer) currentRun() *hostRun {
	if c.run == nil {
		c.run = &hostRun{startedAt: c.StartedAt, done: make(chan struct{})}
	}

	return c.run
}

// Settle an elapsed deadline before exposing the restored process to Spark.
func (h *containerHost) resumeConsoleExitLocked(c *hostContainer) error {
	deadline := c.PendingConsoleExit.Deadline
	if !time.Now().Before(deadline) {
		return h.exit(c, gameConsoleExit)
	}

	c.stopSent = true
	run := c.currentRun()

	h.stops.Go(func() {
		if err := h.delayExit(context.Background(), c, run, gameConsoleExit, deadline); err != nil {
			slog.Error("Development game shutdown", "container", c.Name, "error", err)
		}
	})

	return nil
}

func (c *hostContainer) endRun() {
	if c.Status == "running" {
		c.finishRun()
	}
}

func (c *hostContainer) finishRun() {
	run := c.currentRun()
	run.logs, run.end = c.Logs, c.End
	close(run.done)
	c.previous, c.run = run, nil
	c.stopSent = false
	c.managedStops = 0
}

func (h *containerHost) close() {
	h.mu.Lock()

	h.closed = true
	for _, c := range h.containers {
		c.endRun()
		c.notify()
	}
	h.mu.Unlock()
	h.stops.Wait()
}

type exitSource int

const (
	managedStop exitSource = iota
	gameConsoleExit
)

func (c *hostContainer) lastRunTime() time.Time {
	at := c.StartedAt
	if c.LastLogAt.After(at) {
		at = c.LastLogAt
	}

	if c.FinishedAt.After(at) {
		at = c.FinishedAt
	}

	return at
}

func (h *containerHost) exit(c *hostContainer, source exitSource) error {
	return h.exitWithLog(c, source, "")
}

func (h *containerHost) exitWithLog(c *hostContainer, source exitSource, text string) error {
	if c.Status != "running" {
		if text == "" {
			return nil
		}

		return h.appendOutput(c, text)
	}

	// A console shutdown is a clean process exit, not a Docker stop. Read
	// the live policy, including any temporary override for a panel action.
	restart := source == gameConsoleExit && c.managedStops == 0 && c.Policy == string(model.RestartUnlessStopped)
	now := h.opts.Now().UTC()
	next := *c
	next.appendLog(text, now)
	next.Status = "exited"
	next.PendingConsoleExit = nil

	next.FinishedAt = now
	if last := c.lastRunTime(); next.FinishedAt.Before(last) {
		next.FinishedAt = last
	}

	err := h.commitLocked(c, &next)
	if !restart || c.Status != "exited" {
		return err
	}

	return errors.Join(err, h.startLocked(c))
}
