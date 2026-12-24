package service

import (
	"context"
	"net/http"
	"strings"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
)

type pluginLogins struct {
	publicURL string
	secrets   interface{ Get(string) (string, error) }
	transport http.RoundTripper
}

// PluginLoginCallbackURL reports the redirect to register with the issuer, or
// an empty string when the panel origin cannot support plugin sign-in.
func PluginLoginCallbackURL(publicURL, id string) string {
	origin, path := pluginLoginCallback(publicURL, id)
	return origin + path
}

func pluginLoginCallback(publicURL, id string) (origin, path string) {
	path = plugins.LoginCallbackPath(id)
	if path == "" || !validLoginOrigin(publicURL) {
		return "", ""
	}

	return strings.TrimRight(publicURL, "/"), path
}

// PluginLogins supplies approved, link-only registrations. Installation
// settings and secret references stay on the host side of this adapter.
func PluginLogins(publicURL string, secrets interface{ Get(string) (string, error) }) LoginSource {
	return &pluginLogins{publicURL: publicURL, secrets: secrets}
}

func (r *pluginLogins) registrations(ctx context.Context, store *repository.AuthRepository) ([]loginRegistration, error) {
	if !validLoginOrigin(r.publicURL) {
		return nil, nil
	}

	items, err := store.LoginPlugins(ctx)
	if err != nil {
		return nil, err
	}

	result := make([]loginRegistration, 0, len(items))
	for _, item := range items {
		m := item.Manifest
		authority := item.Authority
		result = append(result, loginRegistration{
			option:    LoginOption{ID: m.ID, Name: m.Name, Issuer: m.AuthProvider.Issuer, Revision: tokenHash(item.Generation + "\x00" + authority.ProviderID())},
			authority: authority,
			discover:  func(ctx context.Context) (beginLogin, error) { return r.discover(ctx, &item.Installation) },
		})
	}

	return result, nil
}

func (r *pluginLogins) discover(ctx context.Context, item *plugins.Installation) (beginLogin, error) {
	origin, path := pluginLoginCallback(r.publicURL, item.Manifest.ID)
	config := OIDCConfig{Issuer: item.Manifest.AuthProvider.Issuer, ClientID: item.Settings[plugins.AuthClientIDKey], PublicURL: origin}
	client := &http.Client{
		Timeout:       15 * time.Second,
		Transport:     pluginLoginTransport{issuer: config.Issuer, next: r.transport},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	ref := item.Secrets[plugins.AuthClientSecretKey]

	settings := oidcSettings{callback: path, client: client, publicClient: ref == "",
		allowEndpoint: func(url string) bool { return pluginEndpoint(config.Issuer, url) },
	}
	if ref != "" {
		settings.loadSecret = func() (string, error) {
			if r.secrets == nil {
				return "", ErrAuthentication
			}

			return r.secrets.Get(ref)
		}
	}

	return discoverOIDC(ctx, config, settings)
}

// Constrain both browser navigation and back-channel requests to the reviewed
// origin. Discovery cannot inject OAuth parameters or select another host.
func pluginEndpoint(issuer, endpoint string) bool {
	host, _, _ := strings.Cut(strings.TrimPrefix(issuer, "https://"), "/")
	return strings.HasPrefix(endpoint, "https://"+host+"/") && !strings.Contains(endpoint, "?") && plugins.ValidUpdateURL(endpoint)
}

type pluginLoginTransport struct {
	issuer string
	next   http.RoundTripper
}

func (t pluginLoginTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !pluginEndpoint(t.issuer, req.URL.String()) {
		return nil, ErrAuthentication
	}

	transport := t.next
	if transport == nil {
		transport = publicTransport(req.Context())
	}

	response, err := transport.RoundTrip(req)
	if err != nil {
		return nil, err
	}

	response.Body = http.MaxBytesReader(nil, response.Body, 1<<20)

	return response, nil
}

func (r *pluginLogins) active(ctx context.Context, store *repository.AuthRepository, provider string) (bool, error) {
	if !validLoginOrigin(r.publicURL) {
		return false, nil
	}

	return store.PluginLoginActive(ctx, provider)
}
