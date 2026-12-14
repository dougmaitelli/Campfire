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

// policyFailureHost models an update whose acknowledgement fails after the
// change is visible, possibly after the server name has been reused.
type policyFailureHost struct {
	ContainerHost
	id, state, policy string
	afterDisable      func() error
}

func (h *policyFailureHost) ContainerStatus(ctx context.Context, key string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	if h.id == "" || (key != h.id && key != container("server")) {
		return "", ErrContainerNotFound
	}

	return h.state, nil
}

func (h *policyFailureHost) RestartPolicy(ctx context.Context, key string) (string, string, error) {
	_, err := h.ContainerStatus(ctx, key)
	return h.id, h.policy, err
}

func (h *policyFailureHost) SetRestartPolicy(ctx context.Context, key, policy string) error {
	if _, err := h.ContainerStatus(ctx, key); err != nil {
		return err
	}

	h.policy = policy
	if policy == "no" {
		return h.afterDisable()
	}

	return nil
}

func TestDisableRestartFailureReconcilesOriginalContainer(t *testing.T) {
	for _, state := range []string{"running", "paused", "restarting", "exited", "missing", "replaced"} {
		t.Run(state, func(t *testing.T) {
			const original = "on-failure:5"

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			disableErr := errors.New("failed after publishing policy")
			host := &policyFailureHost{id: "original-id", state: "running", policy: original}
			want := original
			host.afterDisable = func() error {
				cancel()

				switch state {
				case "missing":
					host.id = ""
				case "replaced":
					host.id, host.policy = "replacement-id", "always"
				default:
					host.state = state
				}

				return disableErr
			}

			switch state {
			case "missing", "exited":
				want = "no"
			case "replaced":
				want = "always"
			}

			m := &Manager{containerHost: host}

			err := m.withRestartDisabled(ctx, "server", func() error {
				t.Fatal("stop attempted after disabling restart failed")
				return nil
			})
			if !errors.Is(err, disableErr) || host.policy != want {
				t.Fatalf("got policy %q, err %v; want %q, original update error", host.policy, err, want)
			}
		})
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
