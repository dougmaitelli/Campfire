//go:build !production

package agent

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
	"campfire/internal/spark/runtime"
)

func localSession(t *testing.T, store *ConfigurationStore, servers ...string) *InProcessSession {
	t.Helper()

	store.Directory = t.TempDir()
	for _, server := range servers {
		if _, err := store.Deploy(t.Context(), "node", deploymentFixture("node", server)); err != nil {
			t.Fatal(err)
		}
	}

	s, err := NewInProcessSession(store, "node", nil)
	if err != nil {
		t.Fatal(err)
	}

	return s
}

func localCommand(ctx context.Context, s *InProcessSession, cmd protocol.Command) <-chan error {
	done := make(chan error, 1)
	cmd.ID = "command"

	cmd.Deadline = time.Now().Add(protocol.CommandTimeout(cmd))
	go func() {
		_, err := s.Execute(ctx, cmd)
		done <- err
	}()

	return done
}

func TestInProcessRemoteBackupFollowsRuntime(t *testing.T) {
	s := localSession(t, &ConfigurationStore{Runtime: &runtime.Manager{}})
	if err := s.Require(protocol.CapabilityBackupRemote); err == nil {
		t.Fatal("advertised downloads without a transport")
	}

	if err := s.Require(protocol.CapabilityJobs, protocol.CapabilityBackups, protocol.CapabilityGameIntegration); err != nil {
		t.Fatal(err)
	}

	manager := runtime.New(t.Context(), t.TempDir())
	t.Cleanup(manager.Close)

	s = localSession(t, &ConfigurationStore{Runtime: manager})
	if err := s.Require(protocol.CapabilityBackupRemote); err != nil {
		t.Fatal("session suppressed configured downloads", err)
	}
}

func TestInProcessInlineCommandsHoldReader(t *testing.T) {
	for _, first := range []protocol.Command{
		{Name: protocol.UpdateSpark, SparkVersion: "v2"},
		{Name: protocol.ReinstallSpark, SparkVersion: "v2"},
		{Name: protocol.ServerFiles, Files: &model.FileRequest{ServerID: "one", Operation: model.FileOperationRead}},
	} {
		t.Run(string(first.Name), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rt := &waitingSearchRuntime{make(chan struct{}, 4), make(chan struct{})}
				store := &ConfigurationStore{Runtime: rt, Update: func(ctx context.Context, _ string, _ bool) (string, error) {
					rt.started <- struct{}{}

					select {
					case <-ctx.Done():
						return "", ctx.Err()
					case <-rt.release:
						return "", nil
					}
				}}
				s := localSession(t, store, "one", "two")

				ctx, stop := context.WithCancel(t.Context())
				defer stop()

				inline := localCommand(ctx, s, first)
				select {
				case <-rt.started:
				case err := <-inline:
					t.Fatalf("first command finished without starting: %v", err)
				}

				upload := localCommand(ctx, s, protocol.Command{Name: protocol.ServerFiles, Files: &model.FileRequest{ServerID: "one", Operation: model.FileOperationUploadChunk}})
				action := protocol.Command{Name: protocol.ServerAction, Runtime: &model.RuntimeRequest{ServerID: "two", Action: model.ServerActionStart}}
				start := localCommand(ctx, s, action)

				queuedCtx, cancel := context.WithCancel(ctx)
				defer cancel()

				queued := localCommand(queuedCtx, s, action)

				synctest.Wait()

				select {
				case <-rt.started:
					t.Fatal("upload started during inline command")
				case err := <-start:
					t.Fatalf("action finished during inline command: %v", err)
				default:
				}

				cancel()
				synctest.Wait()

				select {
				case err := <-queued:
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("canceled queued action: %v", err)
					}
				default:
					t.Fatal("canceled action still waiting for the reader")
				}

				close(rt.release)

				for _, done := range []<-chan error{inline, start, upload} {
					if err := <-done; err != nil {
						t.Fatal(err)
					}
				}
			})
		})
	}
}

func TestInProcessUploadReleasesReaderButFencesServerAndUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rt := &waitingSearchRuntime{make(chan struct{}, 1), make(chan struct{})}
		s := localSession(t, &ConfigurationStore{Runtime: rt}, "one", "two")

		ctx, stop := context.WithCancel(t.Context())
		defer stop()

		upload := localCommand(ctx, s, protocol.Command{Name: protocol.ServerFiles, Files: &model.FileRequest{ServerID: "one", Operation: model.FileOperationUploadChunk}})
		select {
		case <-rt.started:
		case err := <-upload:
			t.Fatalf("upload finished without starting: %v", err)
		}

		status := func(server string) protocol.Command {
			return protocol.Command{Name: protocol.ServerAction, Runtime: &model.RuntimeRequest{ServerID: server, Action: model.ServerActionStatus}}
		}
		for _, cmd := range []protocol.Command{status("one"), {Name: protocol.UpdateSpark}, status("two")} {
			done := localCommand(ctx, s, cmd)

			synctest.Wait()

			select {
			case err := <-done:
				if cmd.Runtime != nil && cmd.Runtime.ServerID == "two" {
					if err != nil {
						t.Fatalf("unrelated status during upload: %v", err)
					}
				} else if refusal, ok := errors.AsType[*protocol.CommandError](err); !ok || refusal.Code != protocol.CommandErrorCode(model.FileBusy) {
					t.Fatalf("%s was not fenced by upload: %v", cmd.Name, err)
				}
			default:
				t.Fatalf("%s blocked behind worker", cmd.Name)
			}
		}

		close(rt.release)

		if err := <-upload; err != nil {
			t.Fatal(err)
		}

		if err := <-localCommand(ctx, s, status("one")); err != nil {
			t.Fatalf("upload did not release its server: %v", err)
		}
	})
}

type localConsoleRuntime struct{ waitingSearchRuntime }

func (*localConsoleRuntime) StreamConsole(ctx context.Context, _ model.Deployment, _ func(string) error) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestInProcessConsoleAndSparkLogsShareSlots(t *testing.T) {
	s := localSession(t, &ConfigurationStore{Runtime: &localConsoleRuntime{}}, "one")
	server := func(ctx context.Context, emit func(model.ConsoleEvent) error) error {
		return s.Console(ctx, "one", emit)
	}
	ctx, stop := context.WithCancel(t.Context())

	var streams sync.WaitGroup

	defer func() { stop(); streams.Wait() }()

	firstCtx, release := context.WithCancel(ctx)
	defer release()

	var released <-chan error

	for i := range 16 {
		stream := s.SparkLogs
		if i%2 == 0 {
			stream = server
		}

		streamCtx := ctx
		done := make(chan error, 1)

		if i == 0 {
			streamCtx = firstCtx
			released = done
		}

		ready := make(chan struct{})

		streams.Go(func() {
			done <- stream(streamCtx, func(e model.ConsoleEvent) error {
				if e.Ready {
					close(ready)
				}

				return nil
			})
		})

		select {
		case <-ready:
		case err := <-done:
			t.Fatalf("subscription %d did not open: %v", i+1, err)
		}
	}

	consumerErr := errors.New("consumer disconnected")

	failConsumer := func(model.ConsoleEvent) error { return consumerErr }
	for _, stream := range []func(context.Context, func(model.ConsoleEvent) error) error{server, s.SparkLogs} {
		if err := stream(ctx, failConsumer); err == nil || err.Error() != "spark console stream limit reached" {
			t.Fatalf("17th subscription: %v", err)
		}
	}

	other := localSession(t, &ConfigurationStore{})
	if err := other.SparkLogs(ctx, failConsumer); !errors.Is(err, consumerErr) {
		t.Fatalf("one Spark exhausted another Spark's slots: %v", err)
	}

	release()

	if err := <-released; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel active console: %v", err)
	}

	if err := s.SparkLogs(ctx, failConsumer); !errors.Is(err, consumerErr) {
		t.Fatalf("reusing canceled console's slot: %v", err)
	}

	var terminal model.ConsoleEvent
	if err := s.Console(ctx, "missing", func(e model.ConsoleEvent) error { terminal = e; return nil }); err != nil || !terminal.End {
		t.Fatalf("reusing failed consumer's slot: %+v, %v", terminal, err)
	}

	if err := server(ctx, failConsumer); !errors.Is(err, consumerErr) {
		t.Fatalf("reusing ended producer's slot: %v", err)
	}
}

func TestInProcessRejectsMissingResult(t *testing.T) {
	s, err := NewInProcessSession(&ConfigurationStore{}, "node", func(string) *model.SparkDiagnostics { return nil })
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Execute(t.Context(), protocol.Command{ID: "id", Name: protocol.DiagnoseSpark, Deadline: time.Now().Add(time.Second)}); err == nil {
		t.Fatal("accepted empty response")
	}
}
