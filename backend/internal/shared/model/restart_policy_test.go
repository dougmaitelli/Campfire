package model

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestRestartPolicyDeploymentCompatibility(t *testing.T) {
	c, e := deploymentSource()

	legacy, err := NewDeployment("server", c, e)
	if err != nil {
		t.Fatal(err)
	}

	c.RestartPolicy = RestartUnlessStopped

	explicit, err := NewDeployment("server", c, e)
	if err != nil || DeploymentHash(legacy) != DeploymentHash(explicit) {
		t.Fatal("default changed deployment revision", err)
	}

	raw, err := json.Marshal(explicit)
	if err != nil || bytes.Contains(raw, []byte(`"restart_policy"`)) {
		t.Fatal("default changed legacy wire representation", err)
	}

	for _, p := range []RestartPolicy{RestartNever, RestartOnFailure} {
		c.RestartPolicy = p

		d, err := NewDeployment("server", c, e)
		if err != nil || d.Configuration.RestartPolicy != p || DeploymentHash(d) == DeploymentHash(legacy) {
			t.Fatal(p, d, err)
		}
	}

	legacy.Configuration.RestartPolicy = "always"
	if legacy.Validate() == nil {
		t.Fatal("accepted unsupported restart policy")
	}
}
