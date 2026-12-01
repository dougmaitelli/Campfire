package runtime

import (
	"campfire/internal/shared/model"
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"testing"
)

type stopPolicyDocker struct {
	*fakeDocker
	after   string
	updates []string
}

func (f *stopPolicyDocker) Run(ctx context.Context, input io.Reader, args ...string) (string, error) {
	switch args[0] {
	case "inspect":
		if args[2] == inspectStopPolicy {
			return "original-container on-failure:5", nil
		}

		if args[len(args)-1] == "original-container" {
			return f.after, nil
		}
	case "update":
		if args[len(args)-1] != "original-container" {
			return "", errors.New("policy change addressed wrong container")
		}

		f.updates = append(f.updates, args[2])

		return "", nil
	case "stop":
		return "", errors.New("stop failed")
	}

	return f.fakeDocker.Run(ctx, input, args...)
}
func TestFailedManualStopPolicy(t *testing.T) {
	for _, action := range []model.ServerAction{model.ServerActionStop, model.ServerActionKill} {
		for _, after := range []string{"running", "exited"} {
			t.Run(string(action)+"/"+after, func(t *testing.T) {
				m, d := fileTestManager(t)
				d.Ember.Stop = ""
				d.Configuration.RestartPolicy = model.RestartNever
				docker := &stopPolicyDocker{fakeDocker: &fakeDocker{states: map[string]string{container(d.ServerID): "running"}}, after: after}

				m.Docker = docker
				if err := m.perform(t.Context(), d, action, &entry{}); err == nil {
					t.Fatal("expected stop failure")
				}

				want := []string{"no"}
				if after == "running" {
					want = append(want, "on-failure:5")
				}

				if !slices.Equal(docker.updates, want) {
					t.Fatalf("updates: %v, want %v", docker.updates, want)
				}
			})
		}
	}
}

func TestInvalidStopCommandPreservesRestartPolicy(t *testing.T) {
	m, d := fileTestManager(t)
	d.Ember.Stop = "quit {{REASON}}"
	d.Configuration.Variables = map[string]string{"REASON": "two\nlines"}
	docker := &stopPolicyDocker{fakeDocker: &fakeDocker{states: map[string]string{container(d.ServerID): "running"}}}

	m.Docker = docker
	if err := m.stop(t.Context(), d); err == nil || len(docker.updates) != 0 {
		t.Fatalf("stop: %v, updates: %v", err, docker.updates)
	}
}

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
