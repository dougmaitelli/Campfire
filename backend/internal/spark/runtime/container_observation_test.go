package runtime

import (
	"testing"

	"campfire/internal/shared/model"
)

func TestInactiveContainerMetrics(t *testing.T) {
	for _, state := range []string{"dead", "exited", "created", "missing"} {
		t.Run(state, func(t *testing.T) {
			m := newTestManager(t.Context(), t.TempDir())
			t.Cleanup(m.Close)

			d := runtimeFixture()
			docker := &fakeDocker{states: make(map[string]string)}

			want := model.RuntimeStateStopped
			if state == "missing" {
				want = model.RuntimeStateNotInstalled
			} else {
				docker.states[container(d.ServerID)] = state
			}

			m.Docker = docker

			usage, err := m.Measure(t.Context(), d)
			if err != nil || usage.State != want || usage.CPUPercent == nil || *usage.CPUPercent != 0 || usage.MemoryBytes == nil || *usage.MemoryBytes != 0 {
				t.Fatalf("usage for %q: %+v, %v", state, usage, err)
			}
		})
	}
}

func TestContainerObservationPolicies(t *testing.T) {
	for _, tc := range []struct {
		state             string
		stopped, inactive bool
	}{
		{"missing", true, true}, {"created", true, true}, {"exited", true, true},
		{"dead", false, true}, {"running", false, false}, {"paused", false, false}, {"restarting", false, false}, {"removing", false, false}, {"", false, false},
	} {
		t.Run(tc.state, func(t *testing.T) {
			m := newTestManager(t.Context(), t.TempDir())
			t.Cleanup(m.Close)

			const id = "test-server"

			docker := &fakeDocker{states: make(map[string]string)}
			if tc.state != "missing" {
				docker.states[container(id)] = tc.state
			}

			m.Docker = docker
			if err := m.backupStopped(t.Context(), id); (err == nil) != tc.stopped {
				t.Fatalf("maintenance check: %v", err)
			}

			if inactiveOrMissing(tc.state) != tc.inactive {
				t.Fatalf("rollback inactivity for %q: want %v", tc.state, tc.inactive)
			}

			if tc.inactive {
				if image, err := m.confirmRuntime(t.Context(), id, &entry{}); err != nil || image != "" {
					t.Fatalf("rollback confirmation: %q, %v", image, err)
				}
			}
		})
	}
}
