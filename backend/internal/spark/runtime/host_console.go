package runtime

import (
	"context"
	"io"
	"sync"
)

// hostConsoleLog keeps recent console output from the current host operation,
// separate from container logs. Writing does not wait for console readers.
type hostConsoleLog struct {
	mu   sync.Mutex
	tail boundedOutput
	end  int64
}

func (l *hostConsoleLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	n, err := l.tail.Write(p)
	l.end += int64(n)

	return n, err
}

func (l *hostConsoleLog) since(offset int64) (string, int64) {
	l.mu.Lock()
	defer l.mu.Unlock()

	n := min(l.end-offset, int64(l.tail.Len()))

	return string(l.tail.Bytes()[int64(l.tail.Len())-n:]), l.end
}

func (e *entry) hostConsoleWriter() io.Writer {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.hostConsole == nil {
		e.hostConsole = &hostConsoleLog{}
	}

	return e.hostConsole
}

func (m *Manager) pullImage(ctx context.Context, e *entry, image string) error {
	log := e.hostConsoleWriter()

	if docker, ok := m.Docker.(interface {
		runTo(context.Context, io.Reader, io.Writer, ...string) error
	}); ok {
		return docker.runTo(ctx, nil, log, "pull", image)
	}

	output, err := m.Docker.Run(ctx, nil, "pull", image)
	_, _ = io.WriteString(log, output)

	return err
}
