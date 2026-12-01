package runtime

import (
	"campfire/internal/shared/model"
	"slices"
	"strconv"
	"testing"
)

func TestStopDisablesRestartAndNextStartRestoresSavedPolicy(t *testing.T) {
	for _, policy := range []model.RestartPolicy{"", model.RestartNever, model.RestartOnFailure} {
		t.Run(string(policy.Effective()), func(t *testing.T) {
			m, d := fileTestManager(t)
			docker := &fakeDocker{states: make(map[string]string)}
			m.Docker = docker
			m.Ownership = func(string, string) error { return nil }
			d.Configuration.RestartPolicy = policy

			d.Ember.Stop = ""
			for i, action := range []string{"install", "start", "stop", "start", "kill"} {
				if result := awaitOperation(t, m, d, action, action+strconv.Itoa(i)); result.Error != "" {
					t.Fatal(action, result.Error)
				}
			}

			docker.mu.Lock()
			defer docker.mu.Unlock()

			var policies []string

			for _, args := range docker.calls {
				if i := slices.Index(args, "--restart"); i >= 0 {
					policies = append(policies, args[0]+":"+args[i+1])
				}
			}

			start := "create:" + string(policy.Effective())
			if !slices.Equal(policies, []string{start, "update:no", start, "update:no"}) {
				t.Fatal(policies)
			}
		})
	}
}
