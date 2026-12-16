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
	unlock, err := m.lockImage(ctx, image)
	if err != nil {
		return err
	}
	defer unlock()

	return m.containers().PullImage(ctx, image, e.hostConsoleWriter())
}
