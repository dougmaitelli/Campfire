// Package rpctest exercises the panel-facing RPC contract across transports.
package rpctest

import (
	"context"
	"errors"
	"testing"

	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

// Client is the subset of panel RPCs exercised by Check.
type Client interface {
	ReadDiagnostics(context.Context, string) (*model.SparkDiagnostics, error)
	Files(context.Context, string, model.FileRequest) (model.FileResult, error)
	PruneSpark(context.Context, string) (model.PruneResult, error)
}

// Check expects a diagnostics-only peer with the supplied host sample.
func Check(t *testing.T, connect func(*model.SparkDiagnostics) Client) {
	t.Helper()

	client := connect(&model.SparkDiagnostics{ClockMS: 42})
	_, err := client.PruneSpark(t.Context(), "node")

	var failure *protocol.CommandError
	if !errors.As(err, &failure) || failure.Code != protocol.ErrorUnsupportedCapability {
		t.Errorf("unsupported prune: %v", err)
	}

	_, err = client.Files(t.Context(), "node", model.FileRequest{ServerID: "game"})

	var file *model.FileError
	if !errors.As(err, &file) || file.Code != model.FileErrorCode(protocol.ErrorUnsupportedCapability) {
		t.Errorf("unsupported files: %v", err)
	}

	sample, err := client.ReadDiagnostics(t.Context(), "node")
	if err != nil || sample == nil || sample.ClockMS != 42 {
		t.Fatalf("diagnostics after refusals: %+v, %v", sample, err)
	}

	sample, err = connect(&model.SparkDiagnostics{}).ReadDiagnostics(t.Context(), "node")
	if err == nil || sample != nil {
		t.Errorf("accepted invalid clock: %+v, %v", sample, err)
	}
}
