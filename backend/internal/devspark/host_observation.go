//go:build !production

package devspark

import (
	"context"
	"errors"
	"strings"
	"time"

	"campfire/internal/shared/limits"
	spark "campfire/internal/spark/runtime"
)

// Retain whole timestamped lines with absolute offsets, so slow console readers
// resume at the available tail rather than pinning unbounded output buffers.
func (c *hostContainer) appendLog(text string, at time.Time) {
	if text == "" {
		return
	}
	// A replayed fixture can advance the game clock. Keep subsequent output
	// reachable from the real log monitor's timestamp cursor.
	if at.Before(c.LastLogAt) {
		at = c.LastLogAt
	}

	c.LastLogAt = at
	stamp := at.UTC().Format(time.RFC3339Nano) + " "

	var b strings.Builder

	for line := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
		if len(line) > limits.LogCaptureBytes-len(stamp)-1 {
			line = line[:limits.LogCaptureBytes-len(stamp)-1]
		}

		if b.Len()+len(line)+len(stamp)+1 > limits.LogCaptureBytes {
			c.appendTail(b.String())
			b.Reset()
		}

		b.WriteString(stamp)
		b.WriteString(line)
		b.WriteByte('\n')
	}

	c.appendTail(b.String())
}
func (c *hostContainer) appendTail(chunk string) {
	excess := len(c.Logs) + len(chunk) - limits.LogCaptureBytes
	if excess > 0 {
		drop := excess
		if c.Logs[drop-1] != '\n' {
			drop += strings.IndexByte(c.Logs[drop:], '\n') + 1
		}

		c.Logs = c.Logs[drop:]
	}

	c.Logs += chunk
	c.End += int64(len(chunk))
}

func (h *containerHost) ContainerLogs(ctx context.Context, key string, window spark.LogWindow) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	h.mu.Lock()

	c := h.find(key)
	if c == nil {
		h.mu.Unlock()
		return "", spark.ErrContainerNotFound
	}

	text := c.Logs
	h.mu.Unlock()

	// appendLog maintains whole, chronologically ordered lines. A window is
	// therefore a slice of the captured text, not a second output buffer.
	if !window.Since.IsZero() || !window.Until.IsZero() {
		var start, end int

		for line := range strings.SplitAfterSeq(text, "\n") {
			if line == "" {
				break
			}

			stamp, _, _ := strings.Cut(line, " ")

			at, err := time.Parse(time.RFC3339Nano, stamp)
			if err != nil {
				return "", err
			}

			if !window.Until.IsZero() && at.After(window.Until) {
				break
			}

			end += len(line)
			if at.Before(window.Since) {
				start = end
			}
		}

		text = text[start:end]
	}

	if window.Tail > 0 {
		end := len(strings.TrimSuffix(text, "\n"))
		for range window.Tail {
			end = strings.LastIndexByte(text[:end], '\n')
			if end < 0 {
				break
			}
		}

		text = text[end+1:]
	}

	return text, nil
}

func (h *containerHost) TimestampedLogs(ctx context.Context, name string) (string, error) {
	return h.ContainerLogs(ctx, name, spark.LogWindow{})
}

func (h *containerHost) InspectProcess(ctx context.Context, key string) (spark.ProcessState, error) {
	if err := ctx.Err(); err != nil {
		return spark.ProcessState{}, err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	c := h.find(key)
	if c == nil {
		return spark.ProcessState{}, spark.ErrContainerNotFound
	}

	return spark.ProcessState{ID: c.ID, Status: c.Status, Running: c.Status == "running", StartedAt: c.StartedAt, FinishedAt: c.FinishedAt}, nil
}

// The run's completion channel identifies an execution even if the same
// container starts twice at exactly the same time on the virtual host clock.
func (h *containerHost) gameRun(server string) <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()

	if c := h.containers["campfire-"+server]; !h.closed && c != nil && c.Status == "running" {
		return c.currentRun().done
	}

	return nil
}

func (h *containerHost) ContainerExists(ctx context.Context, name string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	return h.containers[name] != nil, nil
}

func (h *containerHost) Follow(ctx context.Context, name string, emit func(string) error) error {
	return h.followOutput(ctx, name, time.Time{}, false, emit)
}

func (h *containerHost) FollowLogOutput(ctx context.Context, name string, from time.Time, emit func(string) error) error {
	return h.followOutput(ctx, name, from, true, emit)
}

func (h *containerHost) followOutput(ctx context.Context, name string, from time.Time, singleRun bool, emit func(string) error) error {
	h.mu.Lock()

	c := h.containers[name]
	if c == nil {
		h.mu.Unlock()
		return spark.ErrContainerNotFound
	}

	var run *hostRun

	if singleRun {
		// Inspection and attachment are separate calls. A restart between them
		// must not hand the old cursor output from the replacement process.
		if from.IsZero() {
			from = c.StartedAt
		}

		if from.Before(c.StartedAt) {
			run = c.previous
			if run == nil || from.Before(run.startedAt) {
				h.mu.Unlock()
				return nil
			}
		} else if c.Status == "running" && !h.closed {
			run = c.currentRun()
		}
	}

	var offset int64

	for {
		logs, end := c.Logs, c.End

		running, wake := c.Status == "running" && !h.closed, c.wake
		if run != nil && run != c.run {
			logs, end, running = run.logs, run.end, false
		}

		n := min(end-offset, int64(len(logs)))
		text := logs[int64(len(logs))-n:]
		offset = end
		h.mu.Unlock()

		if err := ctx.Err(); err != nil {
			return err
		}

		for !from.IsZero() && text != "" {
			stamp, _, _ := strings.Cut(text, " ")

			at, err := time.Parse(time.RFC3339Nano, stamp)
			if err == nil && !at.Before(from) {
				from = time.Time{}
				break
			}

			_, text, _ = strings.Cut(text, "\n")
		}

		if text != "" {
			if err := emit(text); err != nil {
				return err
			}
		}

		if !running {
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wake:
		}

		h.mu.Lock()
	}
}

func (h *containerHost) Stats(ctx context.Context, name string) (spark.ContainerSample, error) {
	var sample spark.ContainerSample

	h.mu.Lock()

	c := h.containers[name]
	if c == nil || c.Status != "running" {
		h.mu.Unlock()
		return sample, errors.New("container is not running")
	}

	sample.ID = c.ID
	cpus, mem := c.CPULimit, c.MemoryMB
	h.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return sample, err
	}

	now := h.opts.Now().Unix()
	cpu := cpus * float64(15+now%7)
	memory := mem * (1 << 20) * (64 + now%5) / 100
	sample.PreviousCPU.System = 1_000_000
	sample.CPU.System = 2_000_000
	sample.CPU.Online = 1
	sample.CPU.Usage.Total = uint64(max(cpu, 0) * 10_000)
	sample.Memory.Usage = new(uint64(max(memory, 0)))

	return sample, nil
}

// Docker events are an independent bounded feed; the real crash monitor owns
// filtering, intent classification, deduplication, and its on-disk journal.
func (h *containerHost) event(c *hostContainer, action string, at time.Time) {
	if c.Name != "campfire-"+c.Server {
		return
	}

	e := spark.ContainerEvent{Action: action, TimeNano: at.UnixNano(), ContainerID: c.ID, Name: c.Name, ServerID: c.Server}

	if len(h.events) == 128 {
		copy(h.events, h.events[1:])
		h.events = h.events[:127]
	}

	h.events = append(h.events, e)
	h.eventEnd++
	close(h.eventWake)
	h.eventWake = make(chan struct{})
}
func (h *containerHost) FollowCrashEvents(ctx context.Context, emit func(spark.ContainerEvent) error) error {
	var offset int64

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		h.mu.Lock()
		base := h.eventEnd - int64(len(h.events))

		offset = max(offset, base)
		if offset < h.eventEnd {
			event := h.events[offset-base]
			offset++
			h.mu.Unlock()

			if err := emit(event); err != nil {
				return err
			}

			continue
		}

		wake := h.eventWake
		h.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wake:
		}
	}
}
