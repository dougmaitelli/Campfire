package agents

import (
	"testing"

	"campfire/internal/campfire/agents/rpctest"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

func TestRPCParity(t *testing.T) {
	rpctest.Check(t, func(sample *model.SparkDiagnostics) rpctest.Client {
		current := &peer{info: AgentInfo{Protocol: protocol.ProtocolVersion, Capabilities: []string{protocol.CapabilityDiagnostics}}, pending: make(map[string]chan protocol.CommandResponse), outbound: make(chan protocol.Message), done: make(chan struct{})}

		go func() {
			for {
				select {
				case msg := <-current.outbound:
					cmd := msg.Command

					current.mu.Lock()
					reply := current.pending[cmd.ID]
					current.mu.Unlock()

					if reply != nil {
						reply <- protocol.CommandResponse{ID: cmd.ID, Diagnostics: sample}
					}
				case <-t.Context().Done():
					return
				}
			}
		}()

		return &Hub{peers: map[string]*peer{"node": current}}
	})
}
