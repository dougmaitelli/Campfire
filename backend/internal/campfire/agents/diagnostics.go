package agents

import (
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
	"context"
	"errors"
)

// ReadDiagnostics requests a snapshot from the currently negotiated Spark session.
func (h *Hub) ReadDiagnostics(ctx context.Context, id string) (*model.SparkDiagnostics, error) {
	r, err := h.Execute(ctx, id, protocol.Command{Name: protocol.DiagnoseSpark})
	if err != nil {
		return nil, err
	}

	if r.Diagnostics == nil || r.Diagnostics.ClockMS <= 0 {
		return nil, errors.New("invalid Spark diagnostics response")
	}

	return r.Diagnostics, nil
}
