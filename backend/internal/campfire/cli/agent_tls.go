package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"strconv"

	"campfire/internal/campfire/agents"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/settings"
)

const defaultAgentListen = "0.0.0.0:8443"

func printAgentCA(args []string, output io.Writer) error {
	flags := flag.NewFlagSet("campfire agent-ca", flag.ContinueOnError)
	dbSource := registerDatabaseFlag(flags)
	dataDir := registerDataDirFlag(flags)

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}

		return err
	}

	if flags.NArg() != 0 {
		return errors.New("usage: campfire agent-ca [--data-dir PATH]")
	}

	if settings.CampfireAgentTLSCert.Value("") != "" {
		return errors.New("custom agent TLS is configured; use the issuing CA for that certificate")
	}

	certificate, err := agents.ReadServerCA(stateDirectory(*dbSource, *dataDir))
	if err != nil {
		return fmt.Errorf("read generated agent CA: %w", err)
	}

	_, err = output.Write(certificate)

	return err
}

// agentPublicAddress separates the reachable HTTPS address from the bind address.
func agentPublicAddress(listen, advertised, panelHost string) (string, error) {
	if listen == "" {
		return "", nil
	}

	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", errors.New("agent listener must be a host:port address")
	}

	if number, err := strconv.Atoi(port); err != nil || number < 0 || number > limits.MaxPort {
		return "", fmt.Errorf("agent listener port must be between 0 and %d", limits.MaxPort)
	}

	if advertised != "" {
		target, err := url.Parse(advertised)
		if err != nil || target.Scheme != "https" || target.Hostname() == "" || target.User != nil || target.Path != "" && target.Path != "/" || target.RawQuery != "" || target.Fragment != "" || target.Opaque != "" {
			return "", errors.New("agent public URL must be an HTTPS origin without credentials, path, query or fragment")
		}

		if ip, err := netip.ParseAddr(target.Hostname()); err == nil && (ip.IsUnspecified() || ip.Zone() != "") {
			return "", errors.New("agent public URL must use a reachable hostname or IP address")
		}

		if target.Port() != "" {
			if number, err := strconv.Atoi(target.Port()); err != nil || number < limits.MinPort || number > limits.MaxPort {
				return "", fmt.Errorf("agent public URL port must be between %d and %d", limits.MinPort, limits.MaxPort)
			}
		}

		target.Path = ""

		return target.String(), nil
	}

	if panelHost != "" {
		host = panelHost
	}

	if ip, err := netip.ParseAddr(host); host == "" || err == nil && ip.IsUnspecified() {
		host = "localhost"
	}

	address := "https://" + net.JoinHostPort(host, port)

	target, err := url.Parse(address)
	if err != nil || target.Hostname() != host || target.Port() != port {
		return "", errors.New("cannot derive a valid agent HTTPS origin from the listener")
	}

	return address, nil
}

func agentCertificateHosts(address string) []string {
	target, _ := url.Parse(address)

	hosts := []string{target.Hostname()}
	for _, host := range []string{"localhost", "127.0.0.1", "::1"} {
		if host != target.Hostname() {
			hosts = append(hosts, host)
		}
	}

	return hosts
}
