package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"campfire/internal/shared/limits"
)

func TestPullOutputReachesConsoleBeforePullCompletes(t *testing.T) {
	dir := t.TempDir()

	script := `#!/bin/sh
shift 2 # --host socket
case "$1" in
pull) echo 'layer: Pulling'; while [ ! -f "$PULL_TEST_DIR/release" ]; do sleep 0.02; done; echo 'layer: Pull complete' >&2; touch "$PULL_TEST_DIR/created";;
ps) if [ -f "$PULL_TEST_DIR/created" ]; then echo container-id; fi;;
logs) echo 'installer started';;
*) exit 1;;
esac`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("PULL_TEST_DIR", dir)
	m := newTestManager(t.Context(), dir)
	t.Cleanup(m.Close)
	m.Docker = Docker{}
	d := runtimeFixture()

	e, err := m.load(d.ServerID)
	if err != nil {
		t.Fatal(err)
	}

	e.Status.Busy = true
	e.Status.Operation = "update"

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- m.pullImage(ctx, e, "example/image") }()

	var received strings.Builder

	err = m.StreamConsole(ctx, d, func(text string) error {
		received.WriteString(text)

		if strings.Contains(text, "layer: Pulling") {
			return os.WriteFile(filepath.Join(dir, "release"), nil, 0600)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := <-done; err != nil {
		t.Fatal(err)
	}

	if got := received.String(); got != "layer: Pulling\nlayer: Pull complete\ninstaller started\n" {
		t.Fatal(got)
	}
}

func TestHostConsoleRetainsOnlyUnreadTail(t *testing.T) {
	var log hostConsoleLog

	_, _ = log.Write([]byte("first"))
	_, offset := log.since(0)
	_, _ = log.Write([]byte(strings.Repeat("x", limits.LogCaptureBytes) + "end"))

	got, end := log.since(offset)
	if len(got) != limits.LogCaptureBytes || !strings.HasSuffix(got, "end") {
		t.Fatal("missing bounded tail")
	}

	if got, _ := log.since(end); got != "" {
		t.Fatal("duplicate output")
	}
}
