// Package runtime validates and executes panel plugins in isolated WebAssembly instances.
package runtime

import (
	"context"
	"errors"
	"net/http"
	"time"

	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/model"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
)

// Execution outcomes never contain guest data, credentials or provider responses.
var (
	ErrRetry       = errors.New("temporary plugin failure")
	ErrUnsafeRetry = errors.New("plugin execution failed after a possible write")
	ErrFailed      = errors.New("plugin execution failed")
)

// ValidateModule verifies the same imports, signatures and resource limits as
// execution, without invoking any guest code or attaching real capabilities.
func ValidateModule(ctx context.Context, wasm []byte, m plugins.Manifest) error {
	return (&sandbox{Invocation: Invocation{Manifest: m}}).run(ctx, wasm, false)
}

// Execute starts a fresh instance for exactly one authorized trigger. Neither
// guest memory nor the loaded program is retained between invocations.
func Execute(ctx context.Context, wasm []byte, in Invocation) error {
	if in.Trigger == nil || !in.Trigger.Matches(in.Manifest) {
		return ErrFailed
	}

	return (&sandbox{Invocation: in, network: publicNetwork()}).run(ctx, wasm, true)
}

type sandbox struct {
	Invocation
	network       outboundNetwork
	reads, puts   int
	headers       http.Header
	headerCount   int
	headerBytes   uint32
	requests      int
	requestBytes  uint32
	responseBytes int64
	notice        plugins.Notice
	action        model.ServerAction
	wrote         bool
	hostErr       error
}

func (s *sandbox) run(ctx context.Context, wasm []byte, execute bool) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	wasm = boundedModule(wasm)
	if wasm == nil || ctx.Err() != nil {
		return ErrFailed
	}

	config := wazero.NewRuntimeConfigInterpreter().
		WithMemoryLimitPages(memoryPages).
		WithCoreFeatures(api.CoreFeaturesV2 &^ (api.CoreFeatureMultiValue | api.CoreFeatureSIMD)).
		WithDebugInfoEnabled(false).
		WithCloseOnContextDone(true)

	r := wazero.NewRuntimeWithConfig(ctx, config)
	defer func() { _ = r.Close(ctx) }()

	if err := s.bindHost(ctx, r); err != nil {
		return ErrFailed
	}

	// Neither a WebAssembly start section nor wazero's conventional _start
	// entry point is allowed to trigger effects at link time.
	ctx = experimental.WithFunctionListenerFactory(ctx, new(callDepth))

	mod, err := instantiateGuest(ctx, r, wasm)
	if err != nil || ctx.Err() != nil || mod.ExportedMemory("memory") == nil {
		return ErrFailed
	}

	handle := mod.ExportedFunction("handle")
	if handle == nil || len(handle.Definition().ParamTypes()) != 0 {
		return ErrFailed
	}

	results := handle.Definition().ResultTypes()
	if len(results) != 1 || results[0] != api.ValueTypeI32 {
		return ErrFailed
	}

	if !execute {
		return nil
	}

	result, err := handle.Call(ctx)
	// Retrying restarts handle, not just the last request. A later rejection
	// or temporary failure cannot undo a completed write.
	switch {
	case s.hostErr == nil && err == nil && ctx.Err() == nil && result[0] == 0:
		if s.notice.Title != "" {
			s.Notify(s.notice)
		}

		if s.action != "" {
			s.ServerAction(s.action)
		}

		return nil
	case s.wrote:
		return ErrUnsafeRetry
	case s.hostErr != nil:
		return s.hostErr
	case err == nil && ctx.Err() == nil && result[0] == 2:
		return ErrRetry
	default:
		return ErrFailed
	}
}

// Wazero traps panics during Call, not during decoding and compilation. Keep
// that untrusted-input boundary separate from callbacks and delivery outcomes.
func instantiateGuest(ctx context.Context, r wazero.Runtime, wasm []byte) (mod api.Module, err error) {
	defer func() {
		if recover() != nil {
			mod, err = nil, ErrFailed
		}
	}()

	return r.InstantiateWithConfig(ctx, wasm, wazero.NewModuleConfig().WithStartFunctions())
}

// Bound the interpreter's operand stack as well as linear memory. Each frame
// has a bounded body, locals, parameters and at most one result per instruction.
type callDepth int

func (d *callDepth) NewFunctionListener(api.FunctionDefinition) experimental.FunctionListener {
	return d
}

func (d *callDepth) Before(ctx context.Context, _ api.Module, _ api.FunctionDefinition, _ []uint64, _ experimental.StackIterator) {
	// The interpreter checks cancellation at loop headers, but a guest can
	// spend its entire invocation making calls without entering a loop.
	if ctx.Err() != nil || *d >= 64 {
		panic(ErrFailed) // wazero traps host panics at the invocation boundary.
	}

	*d++
}

func (d *callDepth) After(context.Context, api.Module, api.FunctionDefinition, []uint64) {
	*d--
}

func (d *callDepth) Abort(context.Context, api.Module, api.FunctionDefinition, error) {
	*d--
}
