package cli

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"campfire/internal/campfire/agents"
	"campfire/internal/campfire/panelorigin"
	"campfire/internal/shared/settings"
)

func TestAgentCAExportsOnlyExistingPublicTrust(t *testing.T) {
	directory := t.TempDir()
	t.Setenv(settings.CampfireData.EnvironmentName, directory)
	t.Setenv(settings.CampfireAgentTLSCert.EnvironmentName, "")

	var output bytes.Buffer
	if err := printAgentCA(nil, &output); !errors.Is(err, os.ErrNotExist) || output.Len() != 0 {
		t.Fatal("export initialized a missing authority", err)
	}

	server, err := agents.LoadServerTLS(directory, []string{"192.168.1.50"})
	if err != nil {
		t.Fatal(err)
	}

	if err := printAgentCA(nil, &output); err != nil || !bytes.Equal(output.Bytes(), server.PEM()) {
		t.Fatal("export did not match the public enrollment CA", err)
	}

	t.Setenv(settings.CampfireAgentTLSCert.EnvironmentName, "/etc/campfire/custom.crt")
	output.Reset()

	if err := printAgentCA(nil, &output); err == nil || output.Len() != 0 {
		t.Fatal("exported obsolete trust after switching to a custom certificate")
	}
}

func TestAgentPublicAddress(t *testing.T) {
	for _, test := range []struct{ listen, advertised, panel, want string }{
		{defaultAgentListen, "", "https://panel.example.test", "https://panel.example.test:8443"},
		{defaultAgentListen, "", "http://192.168.1.50:8080", "https://192.168.1.50:8443"},
		{"[::]:8443", "", "http://[fd00::1]:8080", "https://[fd00::1]:8443"},
		{defaultAgentListen, "https://192.168.1.50:9443", "https://panel.example.test", "https://192.168.1.50:9443"},
		{"0.0.0.0:8443", "https://agents.example.test:9443/", "https://panel.example.test", "https://agents.example.test:9443"},
		{"0.0.0.0:8443", "", "", "https://localhost:8443"},
		{"[::]:8443", "", "", "https://localhost:8443"},
		{"127.0.0.1:9443", "", "", "https://127.0.0.1:9443"},
		{"[::1]:9443", "", "", "https://[::1]:9443"},
		{":0", "", "", "https://localhost:0"},
		{"", "", "https://panel.example.test", ""},
	} {
		origin, err := panelorigin.Parse(defaultAdminListen, test.panel)
		if err != nil {
			t.Fatal(err)
		}

		got, err := agentPublicAddress(test.listen, test.advertised, origin.Hostname)
		if err != nil || got != test.want {
			t.Fatal(test, got, err)
		}
	}

	for _, address := range []string{"http://agents.test", "https://user:pass@agents.test", "https://agents.test/path", "https://agents.test?query=1", "https://agents.test#fragment", "https://0.0.0.0:8443", "https://[::]:8443", "https://agents.test:99999"} {
		if _, err := agentPublicAddress(defaultAgentListen, address, ""); err == nil {
			t.Fatal("accepted invalid agent address", address)
		}
	}
}
