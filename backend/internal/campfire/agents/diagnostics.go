package agents

import (
	"context"

	"campfire/internal/campfire/agents/rpc"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

// ReadDiagnostics requests a snapshot from the currently negotiated Spark session.
func (h *Hub) ReadDiagnostics(ctx context.Context, id string) (*model.SparkDiagnostics, error) {
	r, err := h.Execute(ctx, id, protocol.Command{Name: protocol.DiagnoseSpark})
	return rpc.Diagnostics(r, err)
}
