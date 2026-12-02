package runtime

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"
)

type absentServerDocker struct {
	outputs map[string]string
	fail    string
	filters []string
}

func (d *absentServerDocker) Run(_ context.Context, _ io.Reader, args ...string) (string, error) {
	if len(args) != 6 || !slices.Equal(args[:5], []string{"container", "ls", "--all", "--quiet", "--filter"}) {
		return "", errors.New("unexpected container check")
	}

	filter := args[5]
	d.filters = append(d.filters, filter)

	if filter == d.fail {
		return "", errors.New("Docker unavailable")
	}

	return d.outputs[filter], nil
}

func TestConfirmServerAbsentRequiresSuccessfulEmptyContainerInventory(t *testing.T) {
	const (
		label = "label=campfire.server=server"
		name  = "name=^/campfire-server(-install)?$"
	)

	for _, tc := range []struct {
		description string
		match       string
		fail        string
		filters     []string
	}{
		{"absent", "", "", []string{label, name}},
		{"renamed labeled container", label, "", []string{label}},
		{"unlabeled named container", name, "", []string{label, name}},
		{"label lookup failed", "", label, []string{label}},
		{"name lookup failed", "", name, []string{label, name}},
	} {
		t.Run(tc.description, func(t *testing.T) {
			m := newTestManager(t.Context(), t.TempDir())
			defer m.Close()

			d := &absentServerDocker{outputs: map[string]string{tc.match: "container-id"}, fail: tc.fail}
			m.Docker = d

			err := m.ConfirmServerAbsent(t.Context(), "server")
			if (err == nil) != (tc.match == "" && tc.fail == "") || !slices.Equal(d.filters, tc.filters) {
				t.Fatal("incorrect absence result", d.filters, err)
			}
		})
	}
}
