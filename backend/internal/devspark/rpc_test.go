//go:build !production

package devspark

import (
	"testing"

	"campfire/internal/campfire/agents/rpctest"
	"campfire/internal/shared/model"
	"campfire/internal/spark/agent"
	"campfire/internal/spark/runtime"
)

func TestRPCParity(t *testing.T) {
	rpctest.Check(t, func(sample *model.SparkDiagnostics) rpctest.Client {
		store := &agent.ConfigurationStore{Directory: t.TempDir()}

		session, err := agent.NewInProcessSession(store, "node", func(string) *model.SparkDiagnostics { return sample })
		if err != nil {
			t.Fatal(err)
		}

		n := &node{manager: &runtime.Manager{}, store: store, session: session, transport: t.Context()}

		return &Runtime{ctx: t.Context(), nodes: map[string]*node{"node": n}}
	})
}
