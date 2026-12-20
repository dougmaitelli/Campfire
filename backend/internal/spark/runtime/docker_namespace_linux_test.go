package runtime

import (
	"context"
	"io"
	"strings"
	"testing"
)

type infoDocker string

func (d infoDocker) Run(context.Context, io.Reader, ...string) (string, error) {
	return string(d), nil
}

func TestDockerNamespacePreflight(t *testing.T) {
	m := &Manager{Docker: infoDocker(`{"SecurityOptions":["name=seccomp,profile=builtin"]}`)}

	m.probeNamespace = m.inspectDockerNamespace
	if err := m.ConfigureDocker(t.Context()); err != nil || m.namespace != nil {
		t.Fatal("rootful preflight", err)
	}

	m.Docker = infoDocker(`{"SecurityOptions":["name=rootless,version=1"],"CgroupVersion":"2","CgroupDriver":"systemd","MemoryLimit":true,"SwapLimit":true,"PidsLimit":true}`)
	if err := m.ConfigureDocker(t.Context()); err == nil || !strings.Contains(err.Error(), "delegated CPU") {
		t.Fatal("accepted rootless daemon without CPU delegation", err)
	}
}
