//go:build !production

package devspark

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"campfire/internal/campfire/agents/rpc"
	"campfire/internal/campfire/service"
	"campfire/internal/devfixture"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
	"campfire/internal/shared/utils"
	"campfire/internal/spark/agent"
	"campfire/internal/spark/runtime"

	"gorm.io/gorm"
)

// Runtime routes panel requests to independent Spark agents in the same process.
type Runtime struct {
	db                 *gorm.DB
	opts               Options
	now                func() time.Time
	root               string
	rootLease          *devfixture.DirectoryLease
	worldLease         *devfixture.DirectoryLease // non-nil only when owned by this runtime
	ctx                context.Context
	cancel             context.CancelFunc
	mu                 sync.Mutex
	nodes              map[string]*node
	holdNext           map[string]bool
	retiring           sync.WaitGroup // nodes already detached when Close takes ownership of the rest
	closeOnce          sync.Once
	preservedInventory bool
	jobExamples        bool
	gameMu             sync.Mutex
	games              *service.GameIntegrationService
	gameSessions       map[string]*gameSession
}

type node struct {
	version  string
	disabled bool

	// Allocated on first use, not on registration. Disabling the transport
	// does not stop an installation or wipe a game running on the host.
	ctx        context.Context
	cancel     context.CancelFunc
	transport  context.Context
	disconnect context.CancelFunc
	requests   sync.WaitGroup
	store      *agent.ConfigurationStore
	manager    *runtime.Manager
	host       *containerHost
	session    *agent.InProcessSession
}

func newRuntime(ctx context.Context, db *gorm.DB, opts Options) (_ *Runtime, err error) {
	if opts.Directory == "" {
		return nil, errors.New("a private Spark data directory is required")
	}

	root, err := filepath.Abs(opts.Directory)
	if err != nil {
		return nil, err
	}

	parent := filepath.Dir(root)

	var worldLease *devfixture.DirectoryLease

	if opts.WorldLease != nil {
		if opts.WorldLease.Path() != parent {
			return nil, errors.New("the Spark data directory is outside the leased world")
		}
	} else {
		if err := os.MkdirAll(parent, 0700); err != nil {
			return nil, err
		}

		worldLease, err = devfixture.LockDirectory(parent, true)
		if err != nil {
			return nil, err
		}

		defer func() {
			if err != nil {
				worldLease.Close()
			}
		}()
	}

	if err := os.Mkdir(root, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}

	rootLease, err := devfixture.LockDirectory(root, false)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(ctx)

	return &Runtime{db: db, opts: opts, now: opts.Now, root: root, rootLease: rootLease, worldLease: worldLease, ctx: ctx, cancel: cancel, nodes: make(map[string]*node)}, nil
}

// nodeLocked resolves the current registration. Never infer a live Spark
// from an ID or from leftover volumes after the operator deleted the Spark.
func (r *Runtime) nodeLocked(id string) (*node, error) {
	n := r.nodes[id]
	if n == nil || n.disabled || id == "mock-offline" || !utils.IsValidResourceID(id) || r.ctx.Err() != nil {
		return nil, errors.New("node is disconnected")
	}

	if n.manager != nil {
		return n, nil
	}

	parent := filepath.Join(r.root, "nodes")
	dir := filepath.Join(parent, id)
	servers := filepath.Join(dir, "servers")

	volumes := filepath.Join(dir, "runtime")
	for _, path := range []string{parent, dir, servers, volumes} {
		if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}

		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}

		if !info.IsDir() {
			return nil, errors.New("invalid Spark node directory")
		}
	}

	host, err := newContainerHost(dir, r.opts)
	if err != nil {
		return nil, err
	}

	store := &agent.ConfigurationStore{Directory: servers}
	host.consumeHold = r.consumeHold
	host.gameCommand = func(ctx context.Context, server, command string, run <-chan struct{}) error {
		d, err := store.Deployment(id, server)
		if err != nil || !d.Configuration.GameIntegration {
			return err
		}

		return r.gameCommand(ctx, id, server, command, run)
	}
	ctx, cancel := context.WithCancel(r.ctx)
	manager := runtime.NewWithHost(ctx, volumes, runtime.Host{Containers: host, RestoreDecoder: r.legacyRestoreDecoder})
	store.Runtime = manager
	store.Update = func(ctx context.Context, version string, reinstall bool) (string, error) {
		if err := manager.CanUpdate(); err != nil {
			return "", err
		}

		return r.installSparkUpdate(ctx, n, id, version, reinstall)
	}

	session, err := agent.NewInProcessSession(store, id, sampleHost)
	if err == nil {
		err = store.RestoreRuntimeMonitors(id)
	}

	if err != nil {
		cancel()
		manager.Close()
		host.close()

		return nil, err
	}

	n.ctx, n.cancel = ctx, cancel
	n.transport, n.disconnect = context.WithCancel(ctx)
	n.store, n.manager, n.host, n.session = store, manager, host, session

	return n, nil
}

// Connected uses the same session admission as commands and feature negotiation.
func (r *Runtime) Connected(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	_, err := r.nodeLocked(id)

	return err == nil
}

// SetSparkDisabled registers a new Spark or changes its current session's availability.
func (r *Runtime) SetSparkDisabled(id string, disabled bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.ctx.Err() != nil {
		return
	}

	n := r.nodes[id]
	if n == nil {
		r.nodes[id] = &node{version: "mock-dev", disabled: disabled}
		return
	}

	if n.disabled != disabled {
		n.disabled = disabled
		if n.manager != nil {
			if disabled {
				n.disconnect()
			} else {
				n.transport, n.disconnect = context.WithCancel(n.ctx)
			}
		}
	}
}

// RemoveSpark revokes admission before cancelling and joining this node alone.
// Removing a panel registration does not erase the host's persistent volumes.
func (r *Runtime) RemoveSpark(id string) {
	r.mu.Lock()
	if r.nodes == nil {
		r.mu.Unlock()
		r.Close() // shutdown already owns this node; join its teardown

		return
	}

	n := r.nodes[id]
	if n != nil {
		delete(r.nodes, id)
		r.retiring.Add(1)
	}
	r.mu.Unlock()

	if n != nil {
		n.close()
		r.retiring.Done()
	}
}

// SparkFeatures returns the negotiated protocol, reported build, and supported commands.
func (r *Runtime) SparkFeatures(id string) (int, string, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	n, err := r.nodeLocked(id)
	if err != nil {
		return 0, "", nil
	}

	return n.store.NegotiatedProtocol, n.version, n.session.Capabilities()
}

// CheckCapabilities preflights features against the session that will execute the command.
func (r *Runtime) CheckCapabilities(id string, required ...string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	n, err := r.nodeLocked(id)
	if err != nil {
		return err
	}

	return n.session.Require(required...)
}

// CheckRuntime checks the features required by a lifecycle request.
func (r *Runtime) CheckRuntime(id string, request model.RuntimeRequest) error {
	return r.CheckCapabilities(id, protocol.RequiredCapabilities(protocol.Command{Name: protocol.ServerAction, Runtime: &request})...)
}

// CheckConsole checks whether the node can stream console output.
func (r *Runtime) CheckConsole(id string) error {
	return r.CheckCapabilities(id, protocol.CapabilityConsole)
}

// Each synchronous transport operation belongs to the caller AND the node
// generation. Close cancels streams, drains callers, then joins Spark workers.
func (r *Runtime) connect(ctx context.Context, id string) (*node, context.Context, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	n, err := r.nodeLocked(id)
	if err != nil {
		return nil, nil, nil, err
	}

	n.requests.Add(1)

	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(n.transport, cancel)

	return n, ctx, func() { stop(); cancel(); n.requests.Done() }, nil
}

// Close cancels active sessions and waits for requests and Spark workers to finish.
func (r *Runtime) Close() {
	r.closeOnce.Do(func() {
		r.mu.Lock()
		r.cancel()
		nodes := r.nodes
		r.nodes = nil
		r.mu.Unlock()

		for _, n := range nodes {
			n.close()
		}

		r.retiring.Wait()
		r.rootLease.Close()

		if r.worldLease != nil {
			r.worldLease.Close()
		}
	})
}

func (n *node) close() {
	if n.manager != nil {
		n.cancel()
		n.requests.Wait()
		n.manager.Close()
		n.host.close()
	}
}

func (n *node) command(ctx context.Context, command protocol.Command) (protocol.CommandResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, protocol.CommandTimeout(command))
	defer cancel()

	command.ID = rand.Text()
	command.Deadline, _ = ctx.Deadline()

	// Match the wire sender: reject unsupported commands before agent admission.
	if err := protocol.RequireCommand(n.session.Capabilities(), command); err != nil {
		return protocol.CommandResponse{}, err
	}

	return n.session.Execute(ctx, command)
}

func (r *Runtime) dispatch(ctx context.Context, spark string, command protocol.Command) (protocol.CommandResponse, error) {
	n, ctx, done, err := r.connect(ctx, spark)
	if err != nil {
		return protocol.CommandResponse{}, err
	}
	defer done()

	if command.Name == protocol.ConfigureServer {
		if err := r.checkConfigurationDelivery(ctx, spark); err != nil {
			return protocol.CommandResponse{}, err
		}
	}

	return n.command(ctx, command)
}

// Deploy delivers a server configuration and returns the node's storage receipt.
func (r *Runtime) Deploy(ctx context.Context, spark string, d model.Deployment) (model.ConfigurationReceipt, error) {
	result, err := r.dispatch(ctx, spark, protocol.Command{Name: protocol.ConfigureServer, Deployment: &d})
	return rpc.Receipt(result, err, d.ServerID)
}

// ReadDiagnostics samples the addressed node's virtual host.
func (r *Runtime) ReadDiagnostics(ctx context.Context, spark string) (*model.SparkDiagnostics, error) {
	result, err := r.dispatch(ctx, spark, protocol.Command{Name: protocol.DiagnoseSpark})
	return rpc.Diagnostics(result, err)
}

// Resource readings describe the virtual host. Live probes share the panel's
// wall clock; the fixture clock is only for simulated events.
func sampleHost(_ string) *model.SparkDiagnostics {
	return &model.SparkDiagnostics{ClockMS: time.Now().UnixMilli(), Load1: new(0.75), LogicalCPUs: new(4), MemoryTotalBytes: new(uint64(16 << 30)), MemoryFreeBytes: new(uint64(6 << 30)), DiskAvailableBytes: new(uint64(30 << 30)), DiskTotalBytes: new(uint64(100 << 30)), DiskUsedBytes: new(uint64(68 << 30))}
}
