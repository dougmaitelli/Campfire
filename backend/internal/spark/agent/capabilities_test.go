package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"campfire/internal/campfire/agents"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
	"campfire/internal/spark/runtime"

	"github.com/gorilla/websocket"
)

type wireQgroup struct{ wireQuota }

func (wireQgroup) Accounting() model.DiskAccounting                 { return model.DiskAccountingQgroup }
func (wireQgroup) DiskUsage(context.Context, string) (int64, error) { return 8192, nil }

func TestBtrfsUsageInStandardMetricsResponse(t *testing.T) {
	manager := runtime.New(t.Context(), t.TempDir())
	t.Cleanup(manager.Close)
	manager.Quota, manager.Docker = wireQgroup{}, &wireDocker{}
	store := &ConfigurationStore{Runtime: manager, Directory: t.TempDir()}

	d := deploymentFixture("node", "game")
	if _, err := store.Deploy(t.Context(), "node", d); err != nil {
		t.Fatal(err)
	}

	volume := filepath.Join(manager.Directory, "game", "data")
	if err := os.MkdirAll(volume, 0700); err != nil {
		t.Fatal(err)
	}

	command := protocol.Command{ID: "metrics", Name: protocol.ServerAction, Deadline: time.Now().Add(time.Second), Runtime: &model.RuntimeRequest{ServerID: "game", Action: model.ServerActionMetrics}}

	res := store.executeNegotiated(t.Context(), "node", command, []string{protocol.CapabilityMetrics})
	if res.Error != nil || res.Status == nil || res.Status.Metrics == nil {
		t.Fatal("missing metrics response", res.Error)
	}

	usage := res.Status.Metrics
	if usage.DiskAccounting != model.DiskAccountingQgroup || usage.DiskBytes == nil || *usage.DiskBytes != 8192 {
		t.Fatalf("expected Btrfs quota-group usage, got %+v", usage)
	}
}

type steamCMDProbeRuntime struct {
	waitingSearchRuntime
	supported bool
}

func (r *steamCMDProbeRuntime) SupportsSteamCMD() bool { return r.supported }

func TestSteamCMDCapabilitiesReflectRuntimeSupport(t *testing.T) {
	for _, supported := range []bool{false, true} {
		store := &ConfigurationStore{Runtime: &steamCMDProbeRuntime{supported: supported}}

		offered := store.capabilities()
		if slices.Contains(offered, protocol.CapabilitySteamCMD) != supported {
			t.Errorf("%s: expected advertised=%t", protocol.CapabilitySteamCMD, supported)
		}
	}
}

type permissionProbeRuntime struct {
	waitingSearchRuntime
	supported bool
}

func (r *permissionProbeRuntime) SupportsRecursivePermissions() bool { return r.supported }
func (*permissionProbeRuntime) Files(_ context.Context, _ model.Deployment, q model.FileRequest) (model.FileResult, error) {
	return model.FileResult{ServerID: q.ServerID}, nil
}

func TestTraversalProbeOnlyRestrictsDependentFileOperations(t *testing.T) {
	rt := &permissionProbeRuntime{}

	store := &ConfigurationStore{Directory: t.TempDir(), Runtime: rt}
	if _, err := store.Deploy(t.Context(), "node", deploymentFixture("node", "game")); err != nil {
		t.Fatal(err)
	}

	offered := store.capabilities()

	for _, op := range []model.FileOperation{model.FileOperationList, model.FileOperationChmod, model.FileOperationCopy, model.FileOperationDiskUsage} {
		cmd := protocol.Command{ID: "cmd", Deadline: time.Now().Add(time.Second), Name: protocol.ServerFiles, Files: &model.FileRequest{ServerID: "game", Operation: op, Recursive: op == model.FileOperationChmod}}

		for _, supported := range []bool{false, true} {
			rt.supported = supported

			res := store.executeNegotiated(t.Context(), "node", cmd, offered)
			if !supported && op != model.FileOperationList {
				if res.Error == nil || res.Error.Code != protocol.ErrorUnsupportedCapability {
					t.Fatalf("%s without traversal: %+v", op, res)
				}
			} else if res.Error != nil {
				t.Fatalf("%s: %v", op, res.Error)
			}
		}
	}
}

func TestJobCapabilityRequiresJobRuntime(t *testing.T) {
	store := &ConfigurationStore{Directory: t.TempDir()}
	if slices.Contains(store.capabilities(), protocol.CapabilityJobs) {
		t.Error("advertised jobs without a runtime")
	}

	store.Runtime = &waitingSearchRuntime{}
	if _, err := store.Deploy(t.Context(), "node", deploymentFixture("node", "game")); err != nil {
		t.Fatal(err)
	}

	manager := runtime.New(t.Context(), t.TempDir())
	t.Cleanup(manager.Close)

	cmd := protocol.Command{ID: "status", Name: protocol.ServerJob, Deadline: time.Now().Add(time.Second), Job: &model.JobRequest{ID: "job", ServerID: "game", Operation: model.JobOperationStatus}}

	res := store.executeNegotiated(t.Context(), "node", cmd, store.capabilities())
	if res.Error == nil || res.Error.Code != protocol.ErrorUnsupportedCapability {
		t.Errorf("dispatched job to runtime without Job: %+v", res.Error)
	}

	store.Runtime = manager

	res = store.executeNegotiated(t.Context(), "node", cmd, store.capabilities())
	if res.Error != nil || res.Job == nil || res.Job.State != model.JobStateAbsent {
		t.Fatalf("job status on standalone Spark: %+v", res)
	}
}

func TestRemoteBackupCapabilityRequiresDownloadSupport(t *testing.T) {
	store := &ConfigurationStore{Runtime: &waitingSearchRuntime{}}
	if slices.Contains(store.capabilities(), protocol.CapabilityBackupRemote) {
		t.Error("advertised off-host downloads without a runtime probe")
	}

	store.Runtime = &runtime.Manager{}

	cmd := protocol.Command{Name: protocol.ServerAction, Runtime: &model.RuntimeRequest{Action: model.ServerActionRestore}}
	if err := protocol.RequireCommand(store.capabilities(), cmd); err != nil {
		t.Fatal("local restore requires a download transport", err)
	}

	cmd.Runtime.BackupSource = &model.BackupSource{}
	if err := protocol.RequireCommand(store.capabilities(), cmd); err == nil {
		t.Error("allowed off-host restore without a download transport")
	}

	manager := runtime.New(t.Context(), t.TempDir())
	t.Cleanup(manager.Close)

	store.Runtime = manager
	if err := protocol.RequireCommand(store.capabilities(), cmd); err != nil {
		t.Fatal("standalone Spark rejected off-host restore", err)
	}
}

func TestQuotaCapabilityReflectsRuntimeSupport(t *testing.T) {
	manager := &runtime.Manager{}
	store := &ConfigurationStore{Runtime: manager}

	offered := store.capabilities()
	if slices.Contains(offered, protocol.CapabilityDiskQuota) {
		t.Fatal("advertised disk quotas without filesystem support")
	}

	_, selected, err := protocol.Negotiate(protocol.Message{Protocol: protocol.ProtocolVersion, Capabilities: offered})
	if err != nil {
		t.Fatal(err)
	}

	for _, action := range []string{"install", "start", "restart", "restore", "update", "update_runtime", "reinstall"} {
		command := protocol.Command{Name: protocol.ServerAction, Runtime: &model.RuntimeRequest{Action: model.ServerAction(action)}}
		if err := protocol.Require(selected, protocol.RequiredCapabilities(command)...); err != nil {
			t.Fatal("optional quotas blocked server operation", action, err)
		}
	}

	if err := protocol.Require(selected, protocol.RequiredCapabilities(protocol.Command{Name: protocol.ServerJob})...); err != nil {
		t.Fatal("optional quotas blocked transfer", err)
	}

	manager.Quota = wireQuota{}

	if !slices.Contains(store.capabilities(), protocol.CapabilityDiskQuota) {
		t.Fatal("working disk quotas were not advertised")
	}
}

func TestLogAlertCapabilityRequiresStreamingRuntime(t *testing.T) {
	manager := &runtime.Manager{}

	store := &ConfigurationStore{Runtime: manager}
	if slices.Contains(store.capabilities(), protocol.CapabilityLogAlerts) {
		t.Fatal("advertised actionable errors without a streaming runtime")
	}

	manager.Docker = runtime.Docker{}

	if !slices.Contains(store.capabilities(), protocol.CapabilityLogAlerts) {
		t.Fatal("Docker log monitoring was not advertised")
	}

	command := protocol.Command{Name: protocol.ConfigureServer, Deployment: &model.Deployment{}}
	if slices.Contains(protocol.RequiredCapabilities(command), protocol.CapabilityLogAlerts) {
		t.Fatal("optional alerts blocked an ordinary deployment")
	}

	command.Deployment.Ember.LogAlerts = []model.LogAlert{{}}
	if !slices.Contains(protocol.RequiredCapabilities(command), protocol.CapabilityLogAlerts) {
		t.Fatal("deployment with alerts did not require a compatible Spark")
	}

	command.Deployment.Ember.LogAlerts = nil

	for _, match := range []model.ReadinessMatch{
		{Value: "Ready"},
		{Value: "^Ready$", Regex: true},
		{Value: "Ready", IgnoreCase: true},
		{Value: "^Ready$", Regex: true, IgnoreCase: true},
	} {
		command.Deployment.Ember.Readiness = &model.Readiness{Any: []model.ReadinessMatch{match}}
		if slices.Contains(protocol.RequiredCapabilities(command), protocol.CapabilityLogAlerts) {
			t.Fatal("readiness incorrectly required the alerts capability", match)
		}
	}
}

func testWireCapabilities(t *testing.T, hub *agents.Hub, id string, config *tls.Config, dial func(context.Context, string, string) (net.Conn, error)) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	dialer := websocket.Dialer{TLSClientConfig: config, NetDialContext: dial, HandshakeTimeout: time.Second}
	connect := func(hello protocol.Message) *websocket.Conn {
		t.Helper()

		conn, response, err := dialer.DialContext(ctx, "wss://panel.test/spark/connect", nil)
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}

		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() { _ = conn.Close() })

		if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}

		if err := conn.WriteJSON(hello); err != nil {
			t.Fatal(err)
		}

		return conn
	}
	hello := protocol.Message{Type: "hello", SparkID: id, Protocol: protocol.ProtocolVersion + 1, MinimumProtocol: protocol.MinimumProtocolVersion, Capabilities: []string{protocol.CapabilityLifecycle, "server.configure.v2", "future.feature.v1"}}
	conn := connect(hello)

	var welcome protocol.Message
	if err := conn.ReadJSON(&welcome); err != nil {
		t.Fatal(err)
	}

	if welcome.Protocol != protocol.ProtocolVersion || !slices.Equal(welcome.Capabilities, []string{protocol.CapabilityLifecycle}) {
		t.Fatal("partial handshake selected wrong features", welcome)
	}

	waitCondition(t, func() bool { return hub.Connected(id) })

	_, _, negotiated, advertised := hub.SparkFeatureReport(id)
	if !slices.Equal(negotiated, welcome.Capabilities) || !slices.Equal(advertised, hello.Capabilities) {
		t.Fatal("feature report lost advertised or negotiated versions", advertised, negotiated)
	}

	_, err := hub.Action(ctx, id, model.RuntimeRequest{ServerID: "game", Action: "metrics"})

	var failure *protocol.CommandError
	if !errors.As(err, &failure) || failure.Code != "unsupported_capability" {
		t.Fatal("unsupported metrics dispatched", err)
	}

	complete := make(chan error, 1)

	go func() {
		_, err := hub.Action(ctx, id, model.RuntimeRequest{ServerID: "game", Action: "status"})
		complete <- err
	}()

	var command protocol.Message
	if err := conn.ReadJSON(&command); err != nil {
		t.Fatal(err)
	}

	if command.Protocol != welcome.Protocol || command.Command == nil || command.Command.Runtime.Action != "status" {
		t.Fatal("session did not use negotiated version", command)
	}

	if err := conn.WriteJSON(protocol.Message{Type: "response", Protocol: welcome.Protocol, Response: &protocol.CommandResponse{ID: command.Command.ID, Status: &model.RuntimeStatus{ServerID: "game", State: "stopped"}}}); err != nil {
		t.Fatal(err)
	}

	if err := <-complete; err != nil {
		t.Fatal(err)
	}
	// A session cannot switch versions after its handshake.
	if err := conn.WriteJSON(protocol.Message{Type: "heartbeat", Protocol: hello.Protocol}); err != nil {
		t.Fatal(err)
	}

	if err := conn.ReadJSON(&welcome); err == nil {
		t.Fatal("post-handshake protocol change accepted")
	}

	_ = conn.Close()

	waitCondition(t, func() bool { return !hub.Connected(id) })

	hello.Protocol = protocol.ProtocolVersion
	hello.Capabilities = protocol.SupportedCapabilities()

	conn = connect(hello)
	if err := conn.ReadJSON(&welcome); err != nil {
		t.Fatal(err)
	}

	waitCondition(t, func() bool { return hub.Connected(id) })

	if err := hub.CheckCapabilities(id, protocol.CapabilityMetrics); err != nil {
		t.Fatal("reconnect retained stale capability set", err)
	}

	_ = conn.Close()

	waitCondition(t, func() bool { return !hub.Connected(id) })

	hello.Protocol, hello.MinimumProtocol = protocol.ProtocolVersion+1, protocol.ProtocolVersion+1

	conn = connect(hello)
	if err := conn.ReadJSON(&welcome); err == nil {
		t.Fatal("incompatible wire range accepted")
	}

	_ = conn.Close()

	if hub.Connected(id) {
		t.Fatal("incompatible session registered")
	}
}
