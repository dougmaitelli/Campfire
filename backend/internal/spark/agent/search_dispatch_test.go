package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"

	"github.com/gorilla/websocket"
)

type waitingSearchRuntime struct{ started, release chan struct{} }

func (*waitingSearchRuntime) SupportsRecursivePermissions() bool { return true }

func (r *waitingSearchRuntime) Files(ctx context.Context, _ model.Deployment, q model.FileRequest) (model.FileResult, error) {
	if q.Operation == model.FileOperationChecksum {
		return model.FileResult{}, nil
	}

	select {
	case r.started <- struct{}{}:
	case <-ctx.Done():
		return model.FileResult{}, ctx.Err()
	}

	select {
	case <-ctx.Done():
		return model.FileResult{}, ctx.Err()
	case <-r.release:
		return model.FileResult{}, nil
	}
}
func (*waitingSearchRuntime) Execute(_ context.Context, d model.Deployment, _ model.RuntimeRequest) (model.RuntimeStatus, error) {
	return model.RuntimeStatus{ServerID: d.ServerID}, nil
}
func TestSessionReadsStatusWhileFileWorkAndHostProbeArePaused(t *testing.T) {
	for _, op := range []model.FileOperation{model.FileOperationSearch, model.FileOperationChmod, model.FileOperationCopy, model.FileOperationDelete, model.FileOperationCompress, model.FileOperationExtract, model.FileOperationDiskUsage, model.FileOperationBackupList, model.FileOperationMkdir, model.FileOperationCompressStart, model.FileOperationExtractStart, model.FileOperationUploadChunk} {
		t.Run(string(op), func(t *testing.T) { checkPausedFileDispatch(t, op) })
	}
}
func checkPausedFileDispatch(t *testing.T, op model.FileOperation) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	rt := &waitingSearchRuntime{make(chan struct{}), make(chan struct{})}

	probeStarted, releaseProbe := make(chan struct{}), make(chan struct{})
	defer close(releaseProbe)

	store := &ConfigurationStore{Directory: t.TempDir(), Runtime: rt, sampleHost: func(string) *model.SparkDiagnostics {
		close(probeStarted)
		<-releaseProbe

		return &model.SparkDiagnostics{ClockMS: 1}
	}}
	for _, id := range []string{"one", "two"} {
		if _, err := store.Deploy(ctx, "node", deploymentFixture("node", id)); err != nil {
			t.Fatal(err)
		}
	}

	peer := make(chan *websocket.Conn, 1)
	upgrader := websocket.Upgrader{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err == nil {
			peer <- conn
		}
	}))
	defer server.Close()

	var agent sync.WaitGroup
	agent.Go(func() {
		_ = connectAgent(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), "node", nil, nil, store)
	})

	defer func() { cancel(); agent.Wait() }()

	var conn *websocket.Conn
	select {
	case conn = <-peer:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	defer func() { _ = conn.Close() }()

	_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
	read := func() protocol.Message {
		t.Helper()

		var m protocol.Message
		if err := conn.ReadJSON(&m); err != nil {
			t.Fatal(err)
		}

		return m
	}
	write := func(m protocol.Message) {
		t.Helper()

		m.Protocol = protocol.ProtocolVersion
		if err := conn.WriteJSON(m); err != nil {
			t.Fatal(err)
		}
	}
	hello := read()
	write(protocol.Message{Type: protocol.MessageTypeWelcome, Capabilities: hello.Capabilities})

	send := func(cmd protocol.Command) {
		cmd.Deadline = time.Now().Add(3 * time.Second)
		write(protocol.Message{Type: protocol.MessageTypeCommand, Command: &cmd})
	}
	send(protocol.Command{ID: "scan", Name: protocol.ServerFiles, Files: &model.FileRequest{ServerID: "one", Operation: op, Recursive: op == model.FileOperationChmod, Path: "folder", Query: "foo", Mode: 0755}})

	select {
	case <-rt.started:
	case <-ctx.Done():
		t.Fatal("search did not start")
	}

	if op == model.FileOperationDiskUsage {
		for i := range 3 {
			send(protocol.Command{ID: fmt.Sprintf("viewer%d", i), Name: protocol.ServerFiles, Files: &model.FileRequest{ServerID: "one", Operation: op, Path: "folder"}})

			select {
			case <-rt.started:
			case <-ctx.Done():
				t.Fatal("viewer did not start")
			}
		}

		send(protocol.Command{ID: "foreground", Name: protocol.ServerFiles, Files: &model.FileRequest{ServerID: "one", Operation: model.FileOperationChecksum, Path: "file"}})

		if r := read().Response; r == nil || r.ID != "foreground" || r.Error != nil {
			t.Fatal("folder viewers starved checksum", r)
		}
	}

	if !op.IsReadScan() {
		send(protocol.Command{ID: "conflict", Name: protocol.ServerAction, Runtime: &model.RuntimeRequest{ServerID: "one", Action: model.ServerActionStatus}})

		if r := read().Response; r == nil || r.ID != "conflict" || r.Error == nil || r.Error.Code != protocol.CommandErrorCode(model.FileBusy) {
			t.Fatal("same-server operation wasn't fenced", r)
		}
	}

	send(protocol.Command{ID: "probe", Name: protocol.DiagnoseSpark})

	select {
	case <-probeStarted:
	case <-ctx.Done():
		t.Fatal("probe did not start")
	}

	send(protocol.Command{ID: "probe2", Name: protocol.DiagnoseSpark})

	if r := read().Response; r == nil || r.ID != "probe2" || r.Error == nil {
		t.Fatal("second probe not rejected", r)
	}

	send(protocol.Command{ID: "status", Name: protocol.ServerAction, Runtime: &model.RuntimeRequest{ServerID: "two", Action: model.ServerActionStatus}})

	check := func(id string) {
		t.Helper()

		response := read().Response
		if response == nil || response.ID != id || response.Error != nil {
			t.Fatalf("expected %s, got %+v", id, response)
		}
	}
	check("status")
	close(rt.release)

	if op != model.FileOperationDiskUsage {
		check("scan")
		return
	}

	for range 4 {
		if r := read().Response; r == nil || r.Error != nil {
			t.Fatal(r)
		}
	}
}
