package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"time"

	"campfire/internal/campfire/backupstorage"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/panelorigin"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/settings"
)

const defaultAdminListen = "127.0.0.1:8080"

// panelConfig contains resolved values, not live dependencies or flag pointers.
type panelConfig struct {
	version                             bool
	dbSource, stateDir                  string
	listen                              string
	origin                              panelorigin.Origin
	oidc                                service.OIDCConfig
	agentListen, endpoint               string
	tlsCert, tlsKey                     string
	sftpListen, sftpKey                 string
	maxUploadBytes                      int64
	retention                           service.HistoryRetention
	eventRetention                      time.Duration
	eventMaximum                        int
	resourceInterval, resourceRetention time.Duration
	alerts                              service.AlertConfig
	apprise                             service.AppriseConfig
	storage                             backupstorage.Config
}

// parsePanelConfig resolves flags and environment defaults before startup touches
// persistent state. Help and flag diagnostics go to the supplied writer.
func parsePanelConfig(ctx context.Context, args []string, output io.Writer) (panelConfig, error) {
	flags := flag.NewFlagSet("campfire", flag.ContinueOnError)
	flags.SetOutput(output)

	disableLocal, err := settings.CampfireDisableLocalLogin.Bool(flags, false, "require OIDC instead of passwords")
	if err != nil {
		return panelConfig{}, err
	}

	autoLinkEmail, err := settings.CampfireOIDCAutoLinkEmail.Bool(flags, false, "link first-time OIDC logins to an admin-assigned email verified by the provider")
	if err != nil {
		return panelConfig{}, err
	}

	listen := settings.CampfireListen.String(flags, defaultAdminListen, "browser and API listen address")
	dbSource := registerDatabaseFlag(flags)
	dataDir := registerDataDirFlag(flags)
	sftpListen := settings.CampfireSFTPListen.String(flags, "", "optional SFTP listen address")
	sftpKey := settings.CampfireSFTPHostKey.String(flags, "", "persistent SFTP SSH host key")
	maxUpload := settings.CampfireMaxUploadMiB.String(flags, "1024", "maximum upload size in MiB")
	publicURL := settings.CampfirePublicURL.String(flags, "", "browser origin (HTTPS or direct HTTP on a trusted private IP)")
	oidcIssuer := settings.CampfireOIDCIssuer.String(flags, "", "optional OIDC issuer URL")
	oidcClient := settings.CampfireOIDCClientID.String(flags, "", "OIDC client ID")
	oidcSecret := settings.CampfireOIDCClientSecret.String(flags, "", "OIDC client secret")
	agentListen := settings.CampfireAgentListen.String(flags, defaultAgentListen, "dedicated agent HTTPS listener; empty disables it")
	agentPublicURL := settings.CampfireAgentPublicURL.String(flags, "", "reachable agent HTTPS origin; defaults to the panel hostname and agent port")
	tlsCert := settings.CampfireAgentTLSCert.String(flags, "", "agent HTTPS certificate")
	tlsKey := settings.CampfireAgentTLSKey.String(flags, "", "agent HTTPS private key")
	version := flags.Bool(settings.Version.FlagName, false, "print release version and exit")
	auditRetention := settings.CampfireAuditRetentionDays.String(flags, strconv.Itoa(limits.DefaultAuditRetentionDays), "audit record age limit in days; 0 keeps forever")
	operationRetention := settings.CampfireOperationRetentionDays.String(flags, strconv.Itoa(limits.DefaultOperationRetentionDays), "completed operation history age limit in days; 0 keeps forever")
	notificationRetention := settings.CampfireNotificationRetentionDays.String(flags, strconv.Itoa(limits.DefaultNotificationRetentionDays), "inbox and delivery history age limit in days; 0 disables age-based cleanup")
	gameEventRetention := settings.CampfireGameEventRetentionDays.String(flags, strconv.Itoa(int(limits.DefaultGameEventRetention/limits.Day)), "game event retention in days, 1–3650")
	gameEventLimit := settings.CampfireGameEventLimit.String(flags, strconv.Itoa(limits.DefaultGameEventLimit), "retained game events per server, 1–100000")

	runtimeOpts := registerRuntimeSettings(flags)

	if err := flags.Parse(args); err != nil {
		return panelConfig{}, err
	}

	if flags.NArg() != 0 {
		return panelConfig{}, errors.New("unexpected positional arguments")
	}

	if *version {
		return panelConfig{version: true}, nil
	}

	eventDays, err := strconv.Atoi(*gameEventRetention)
	if err != nil || eventDays < limits.MinGameEventRetentionDays || eventDays > limits.MaxGameEventRetentionDays {
		return panelConfig{}, errors.New("game event retention must be 1–3650 days")
	}

	eventMaximum, err := strconv.Atoi(*gameEventLimit)
	if err != nil || eventMaximum < 1 || eventMaximum > limits.MaxGameEventLimit {
		return panelConfig{}, errors.New("game event limit must be 1–100000 per server")
	}

	maxUploadBytes, err := parseMaxUpload(*maxUpload)
	if err != nil {
		return panelConfig{}, err
	}

	retention, err := parseHistoryRetention(*auditRetention, *operationRetention, *notificationRetention)
	if err != nil {
		return panelConfig{}, err
	}

	alerts, apprise, err := runtimeOpts.notificationConfig()
	if err != nil {
		return panelConfig{}, err
	}

	origin, err := panelorigin.Parse(*listen, *publicURL)
	if err != nil {
		return panelConfig{}, err
	}

	endpoint, err := agentPublicAddress(*agentListen, *agentPublicURL, origin.Hostname)
	if err != nil {
		return panelConfig{}, err
	}

	if (*tlsCert == "") != (*tlsKey == "") {
		return panelConfig{}, fmt.Errorf("provide both --%s and --%s, or omit both for generated agent TLS", settings.CampfireAgentTLSCert.FlagName, settings.CampfireAgentTLSKey.FlagName)
	}

	if err := database.ValidateSource(*dbSource); err != nil {
		return panelConfig{}, err
	}

	oidc := service.OIDCConfig{
		Issuer: *oidcIssuer, ClientID: *oidcClient, ClientSecret: *oidcSecret,
		PublicURL: *publicURL, DisableLocal: *disableLocal, AutoLinkEmail: *autoLinkEmail,
	}
	if err := oidc.Validate(); err != nil {
		return panelConfig{}, err
	}

	storage, err := runtimeOpts.backupStorageConfig()
	if err != nil {
		return panelConfig{}, err
	}

	if err := storage.Validate(); err != nil {
		return panelConfig{}, fmt.Errorf("configure backup storage: %w", err)
	}

	interval, resourceRetention, err := runtimeOpts.resourceHistoryConfig()
	if err != nil {
		return panelConfig{}, err
	}

	if err := validateTCPListener(ctx, *listen); err != nil {
		return panelConfig{}, fmt.Errorf("listen for admin API: %w", err)
	}

	if *sftpListen != "" {
		if err := validateTCPListener(ctx, *sftpListen); err != nil {
			return panelConfig{}, fmt.Errorf("listen for SFTP: %w", err)
		}
	}

	stateDir := stateDirectory(*dbSource, *dataDir)
	if *sftpListen != "" && *sftpKey == "" {
		*sftpKey = filepath.Join(stateDir, "sftp_host_key")
	}

	return panelConfig{
		dbSource: *dbSource, stateDir: stateDir,
		listen: *listen, origin: origin, oidc: oidc,
		agentListen: *agentListen, endpoint: endpoint,
		tlsCert: *tlsCert, tlsKey: *tlsKey,
		sftpListen: *sftpListen, sftpKey: *sftpKey,
		maxUploadBytes: maxUploadBytes, retention: retention,
		eventRetention: time.Duration(eventDays) * limits.Day, eventMaximum: eventMaximum,
		resourceInterval: interval, resourceRetention: resourceRetention,
		alerts: alerts, apprise: apprise, storage: storage,
	}, nil
}

// Match net.Listen's port syntax (including service names) without resolving
// the host or binding a socket. The agent listener has its own numeric policy.
func validateTCPListener(ctx context.Context, address string) error {
	_, port, err := net.SplitHostPort(address)
	if err == nil {
		_, err = net.DefaultResolver.LookupPort(ctx, "tcp", port)
	}

	if err != nil {
		return &net.OpError{Op: "listen", Net: "tcp", Err: err}
	}

	return nil
}
