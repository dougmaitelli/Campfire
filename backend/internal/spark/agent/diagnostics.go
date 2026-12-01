package agent

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"campfire/internal/shared/model"

	"golang.org/x/sys/unix"
)

const diagnosticLogLimit = 50

var recentSparkLogs = &diagnosticLogs{}

type diagnosticLogs struct {
	mu      sync.Mutex
	lines   []model.SparkLogLine
	next    uint64
	changed chan struct{}
}

// DiagnosticLogHandler retains a bounded, process-local tail of safe Spark log
// messages. In particular neither errors nor server-controlled attributes leave
// the node. New log messages are private until explicitly reviewed here.
func DiagnosticLogHandler() slog.Handler { return recentSparkLogs }
func (*diagnosticLogs) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelInfo
}
func (l *diagnosticLogs) WithAttrs(_ []slog.Attr) slog.Handler { return l }
func (l *diagnosticLogs) WithGroup(_ string) slog.Handler      { return l }
func (l *diagnosticLogs) Handle(_ context.Context, r slog.Record) error {
	switch r.Message {
	case "Spark enrolled", "Game-data disk quota support", "Spark disconnected; retrying", "Spark connected", "Spark certificate renewal failed; retaining current identity", "Spark certificate renewal failed; retrying", "Spark certificate renewed", "Game event dropped", "Could not save Campfire image inventory":
	default:
		return nil
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.lines) == diagnosticLogLimit {
		l.lines = slices.Delete(l.lines, 0, 1)
	}

	l.lines = append(l.lines, model.SparkLogLine{At: r.Time.Unix(), Level: r.Level.String(), Message: r.Message})

	l.next++
	if l.changed != nil {
		close(l.changed)
		l.changed = nil
	}

	return nil
}
func (l *diagnosticLogs) snapshot() []model.SparkLogLine {
	l.mu.Lock()
	defer l.mu.Unlock()

	return append([]model.SparkLogLine{}, l.lines...)
}

// stream replays the retained tail, then wakes on new allowlisted records. Slow
// subscribers never block logging; if overtaken they reconnect to a fresh tail.
func (l *diagnosticLogs) stream(ctx context.Context, emit func(model.ConsoleEvent) error) error {
	if err := emit(model.ConsoleEvent{Ready: true}); err != nil {
		return err
	}

	var cursor uint64

	first := true

	for {
		l.mu.Lock()

		start := l.next - uint64(len(l.lines))
		if first {
			cursor = start
			first = false
		}

		if cursor < start {
			l.mu.Unlock()
			return fmt.Errorf("spark log subscriber fell behind")
		}

		lines := slices.Clone(l.lines[cursor-start:])

		cursor = l.next
		if l.changed == nil {
			l.changed = make(chan struct{})
		}

		changed := l.changed
		l.mu.Unlock()

		for _, line := range lines {
			if err := emit(model.ConsoleEvent{Content: fmt.Sprintf("%s %s · %s\n", time.Unix(line.At, 0).UTC().Format(time.RFC3339), line.Level, line.Message)}); err != nil {
				return err
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
	}
}

// hostLogicalCPUs uses the same host scope as the load average, rather than
// the CPU quota or affinity of the Spark process.
func hostLogicalCPUs() *int {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	s := bufio.NewScanner(f)
	n := 0

	for s.Scan() {
		identifier, _, _ := strings.Cut(s.Text(), " ")

		suffix, ok := strings.CutPrefix(identifier, "cpu")
		if !ok {
			break
		}

		if _, err := strconv.ParseUint(suffix, 10, 32); err == nil {
			n++
		}
	}

	if s.Err() != nil || n == 0 {
		return nil
	}

	return &n
}
func readDiagnostics(directory string) *model.SparkDiagnostics {
	d := &model.SparkDiagnostics{LogicalCPUs: hostLogicalCPUs()}

	var sys unix.Sysinfo_t
	if unix.Sysinfo(&sys) == nil {
		d.Load1 = new(float64(sys.Loads[0]) / 65536)
		d.MemoryTotalBytes = new(sys.Totalram * uint64(sys.Unit))
		d.MemoryFreeBytes = new(sys.Freeram * uint64(sys.Unit))
	}

	var fs unix.Statfs_t
	if unix.Statfs(filepath.Dir(directory), &fs) == nil {
		d.DiskAvailableBytes = new(fs.Bavail * uint64(fs.Bsize))
		if fs.Blocks > 0 && fs.Bfree <= fs.Blocks {
			d.DiskTotalBytes = new(fs.Blocks * uint64(fs.Bsize))
			d.DiskUsedBytes = new((fs.Blocks - fs.Bfree) * uint64(fs.Bsize))
		}
	}

	d.ClockMS = time.Now().UnixMilli()

	return d
}
