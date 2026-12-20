package service

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/plugins"
	pluginruntime "campfire/internal/campfire/plugins/runtime"
	"campfire/internal/campfire/secretstore"
	"campfire/internal/shared/utils"

	"gorm.io/gorm"
)

// PluginService coordinates package review, encrypted configuration and delivery.
// Generation checks serialize mutations across panel processes, including work
// already claimed while an administrator is changing a grant.
type PluginService struct {
	store      *repository.PluginRepository
	secrets    secretstore.Store
	modules    plugins.ModuleStore
	deployment *DeploymentService
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	mu         sync.Mutex
	active     map[string]context.CancelFunc
}

// NewPluginService does not read, instantiate or start any installed code.
func NewPluginService(db *gorm.DB, stateDir string, deployment *DeploymentService) *PluginService {
	return &PluginService{
		store: repository.NewPluginRepository(db), deployment: deployment, active: make(map[string]context.CancelFunc),
		secrets: secretstore.Store{Directory: filepath.Join(stateDir, "plugin-secrets")},
		modules: plugins.ModuleStore{Directory: filepath.Join(stateDir, "plugins")},
	}
}

func pluginView(item plugins.Installation) plugins.View {
	return plugins.View{
		Manifest: item.Manifest, Digest: item.Digest, Revision: item.Generation, State: item.State, Error: item.Error,
		PreviousSettings: item.PreviousManifest.Settings,
		PreviousVersion:  item.PreviousManifest.Version, PreviousPermissions: item.PreviousManifest.Permissions, PreviousHosts: item.PreviousManifest.Network.Hosts,
		Settings: item.Settings, ConfiguredSecrets: slices.Sorted(maps.Keys(item.Secrets)), ServerIDs: item.ServerIDs,
		Failures: item.Failures, UpdatedAt: item.UpdatedAt,
	}
}

// List returns inventory without modules, secret values or file references.
func (s *PluginService) List(ctx context.Context) ([]plugins.View, error) {
	items, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}

	views := make([]plugins.View, len(items))
	for i, item := range items {
		views[i] = pluginView(item)
	}

	return views, nil
}

// Get reads the active package and its public configuration.
func (s *PluginService) Get(ctx context.Context, id string) (plugins.View, error) {
	item, err := s.store.Get(ctx, id)
	return pluginView(item), err
}

func parsePlugin(ctx context.Context, data []byte) (plugins.Package, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	return plugins.Parse(ctx, data, pluginruntime.ValidateModule)
}

// Preview performs the same admission checks as installation, without saving.
func (s *PluginService) Preview(ctx context.Context, data []byte) (plugins.Manifest, error) {
	p, err := parsePlugin(ctx, data)
	return p.Manifest, err
}

// Install records the reviewed package without granting it access to any server.
func (s *PluginService) Install(ctx context.Context, data []byte) (plugins.View, error) {
	p, err := parsePlugin(ctx, data)
	if err != nil {
		return plugins.View{}, err
	}

	return s.publishModule(ctx, p, nil)
}

// Keep the publication lock through both the catalog decision and any removal.
func (s *PluginService) publishModule(ctx context.Context, p plugins.Package, previous *plugins.Installation) (plugins.View, error) {
	dir, err := s.modules.Lock()
	if err != nil {
		return plugins.View{}, err
	}
	defer s.releaseSecrets(dir)

	var item plugins.Installation

	id := p.Manifest.ID

	hash, created, err := s.modules.Publish(dir, p)
	if err == nil {
		if previous == nil {
			item = plugins.Installation{
				Manifest: p.Manifest, Digest: p.Digest, ModuleDigest: hash, State: "installed",
				Settings: map[string]string{}, Secrets: map[string]string{}, ServerIDs: []string{},
				Generation: rand.Text(), UpdatedAt: time.Now().Unix(),
			}
			err = s.store.Create(ctx, item)
		} else {
			item = replacePlugin(*previous, p.Manifest, p.Digest, hash)
			err = s.saveInstallation(ctx, &item)
		}
	}

	if err != nil {
		if created && !errors.Is(err, repository.ErrPluginCommitUnknown) {
			s.removeRejectedModule(dir, id, p.Digest)
		}

		return plugins.View{}, pluginCommitError(id, err)
	}

	// After a rollback the uploaded package may itself be the retained version.
	if previous != nil && previous.PreviousDigest != "" && previous.PreviousDigest != p.Digest && previous.PreviousDigest != previous.Digest {
		if err := s.modules.RemoveVersion(dir, id, previous.PreviousDigest); err != nil {
			slog.Warn("could not remove superseded plugin version", "plugin", id)
		}
	}

	return pluginView(item), nil
}

// A rejected upload may have repaired a missing file. Consult the current
// catalog, not the revision reviewed before acquiring the publication lock.
func (s *PluginService) removeRejectedModule(dir *os.File, id, digest string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	current, err := s.store.Get(ctx, id)
	if err != nil && !errors.Is(err, plugins.ErrNotFound) {
		slog.Warn("could not check rejected plugin version", "plugin", id)
		return
	}

	if digest == current.Digest || digest == current.PreviousDigest {
		return
	}

	if err := s.modules.RemoveVersion(dir, id, digest); err != nil {
		slog.Warn("could not remove rejected plugin version", "plugin", id)
	}
}

// Check the revision the operator saw, then use the same generation for the
// repository's atomic compare-and-swap in case another write races this one.
func (s *PluginService) reviewed(ctx context.Context, id, revision string) (plugins.Installation, error) {
	item, err := s.store.Get(ctx, id)
	if err != nil {
		return plugins.Installation{}, err
	}

	if item.Generation != revision {
		return plugins.Installation{}, plugins.ErrConflict
	}

	return item, nil
}

func (s *PluginService) editable(ctx context.Context, id, revision string) (plugins.Installation, error) {
	item, err := s.reviewed(ctx, id, revision)
	if err != nil {
		return plugins.Installation{}, err
	}

	if item.State == "enabled" {
		return plugins.Installation{}, plugins.ErrConflict
	}

	return item, nil
}

// Hold the publication lock until the database has decided which references
// can be removed. Unacknowledged cleanup is safe to repeat after a restart.
func (s *PluginService) releaseSecrets(dir *os.File) {
	defer func() { _ = dir.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	refs, err := s.store.PendingSecrets(ctx)
	if err != nil {
		slog.Warn("could not load pending plugin credential cleanup")
		return
	}

	removed := refs[:0]
	for _, ref := range refs {
		if s.secrets.Delete(ref) == nil {
			removed = append(removed, ref)
		}
	}

	if len(removed) != len(refs) {
		slog.Warn("could not remove retired plugin credentials")
	}

	if len(removed) != 0 && s.store.ForgetSecrets(ctx, removed) != nil {
		slog.Warn("could not acknowledge plugin credential cleanup")
	}
}

func pluginCommitError(id string, err error) error {
	if errors.Is(err, repository.ErrPluginCommitUnknown) {
		slog.Error("could not confirm plugin commit", "plugin", id)
		return plugins.ErrUnavailable
	}

	return err
}

func (s *PluginService) save(ctx context.Context, item plugins.Installation) (plugins.View, error) {
	if err := s.saveInstallation(ctx, &item); err != nil {
		return plugins.View{}, pluginCommitError(item.Manifest.ID, err)
	}

	return pluginView(item), nil
}

func (s *PluginService) saveInstallation(ctx context.Context, item *plugins.Installation) error {
	generation := item.Generation
	item.Generation = rand.Text()
	item.UpdatedAt = time.Now().Unix()
	item.Failures, item.Error = 0, ""

	revoked, err := s.store.Save(ctx, item, generation)
	if err != nil {
		return err
	}

	if revoked != "" {
		s.mu.Lock()
		if cancel := s.active[revoked]; cancel != nil {
			cancel()
		}
		s.mu.Unlock()
	}

	return nil
}

// Update accepts newer releases only. Rollback is the only downgrade path.
func (s *PluginService) Update(ctx context.Context, id, revision string, data []byte) (plugins.View, error) {
	item, err := s.editable(ctx, id, revision)
	if err != nil {
		return plugins.View{}, err
	}

	p, err := parsePlugin(ctx, data)
	if err != nil {
		return plugins.View{}, err
	}

	if !p.Manifest.Newer(item.Manifest) {
		return plugins.View{}, plugins.ErrInvalid
	}

	return s.publishModule(ctx, p, &item)
}

// Rollback restores the retained module, not a historical set of grants.
func (s *PluginService) Rollback(ctx context.Context, id, revision string) (plugins.View, error) {
	item, err := s.editable(ctx, id, revision)
	if err != nil {
		return plugins.View{}, err
	}

	if item.PreviousDigest == "" {
		return plugins.View{}, plugins.ErrConflict
	}

	m := item.PreviousManifest
	if !m.Valid() || m.ID != id {
		return plugins.View{}, plugins.ErrInvalid
	}

	dir, err := s.modules.Lock()
	if err != nil {
		return plugins.View{}, err
	}
	defer s.releaseSecrets(dir)

	if _, err := s.modules.Read(id, item.PreviousDigest, item.PreviousModuleDigest); err != nil {
		return plugins.View{}, err
	}

	return s.save(ctx, replacePlugin(item, m, item.PreviousDigest, item.PreviousModuleDigest))
}

func replacePlugin(item plugins.Installation, m plugins.Manifest, digest, hash string) plugins.Installation {
	old := item.Manifest
	item.PreviousManifest, item.PreviousDigest, item.PreviousModuleDigest = old, item.Digest, item.ModuleDigest
	item.Manifest, item.Digest, item.ModuleDigest, item.State = m, digest, hash, "disabled"
	previous := item.Secrets
	item.Secrets = make(map[string]string)
	settings := make(map[string]string)

	for _, field := range m.Settings {
		if !slices.ContainsFunc(old.Settings, func(f plugins.Setting) bool { return f.Key == field.Key && f.Type == field.Type }) {
			continue
		}

		if ref := previous[field.Key]; ref != "" {
			item.Secrets[field.Key] = ref
		} else if value := item.Settings[field.Key]; value != "" {
			settings[field.Key] = value
		}
	}

	item.Settings = settings

	return item
}

// Configure replaces ordinary settings. Only an explicit empty secret clears
// an existing credential. Never persist a credential as a public setting.
func (s *PluginService) Configure(ctx context.Context, id, revision string, c plugins.Config) (plugins.View, error) {
	item, err := s.reviewed(ctx, id, revision)
	if err != nil {
		return plugins.View{}, err
	}

	if item.Digest != c.Digest {
		return plugins.View{}, plugins.ErrConflict
	}

	if len(c.ServerIDs) > 256 || len(c.Settings) > len(item.Manifest.Settings) {
		return plugins.View{}, plugins.ErrInvalid
	}

	for i, server := range c.ServerIDs {
		if !utils.IsValidResourceID(server) || slices.Contains(c.ServerIDs[:i], server) {
			return plugins.View{}, plugins.ErrInvalid
		}
	}

	previous := item.Secrets
	item.Settings = make(map[string]string)
	item.Secrets = make(map[string]string)
	item.ServerIDs = c.ServerIDs
	remaining := len(c.Settings)
	changesSecrets := false

	for _, field := range item.Manifest.Settings {
		value, ok := c.Settings[field.Key]
		if item.State == "enabled" && field.Required && value == "" && (ok || previous[field.Key] == "") {
			return plugins.View{}, plugins.ErrInvalid
		}

		if !ok {
			if ref := previous[field.Key]; ref != "" {
				item.Secrets[field.Key] = ref
			}

			continue
		}

		remaining--

		if field.Type == "secret" && (value != "" || previous[field.Key] != "") {
			changesSecrets = true
		}

		if value == "" {
			continue
		}

		if !field.Accepts(value) {
			return plugins.View{}, plugins.ErrInvalid
		}

		if field.Type != "secret" {
			item.Settings[field.Key] = value
		}
	}

	if remaining != 0 {
		return plugins.View{}, plugins.ErrInvalid
	}

	if !changesSecrets {
		return s.save(ctx, item)
	}

	dir, err := s.modules.Lock()
	if err != nil {
		return plugins.View{}, err
	}
	defer s.releaseSecrets(dir)

	track := func(ref string) error { return s.store.TrackSecret(ctx, ref) }

	for _, field := range item.Manifest.Settings {
		if field.Type != "secret" || c.Settings[field.Key] == "" {
			continue
		}

		ref, err := s.secrets.PutTracked(c.Settings[field.Key], track)
		if err != nil {
			return plugins.View{}, plugins.ErrUnavailable
		}

		item.Secrets[field.Key] = ref
	}

	return s.save(ctx, item)
}

func sameGrant(expected, approved []string) bool {
	if len(expected) != len(approved) {
		return false
	}

	for _, value := range expected {
		if !slices.Contains(approved, value) {
			return false
		}
	}

	return true
}

// Enable requires approval of the exact package, permissions and destinations.
func (s *PluginService) Enable(ctx context.Context, id, revision string, a plugins.Approval) (plugins.View, error) {
	item, err := s.editable(ctx, id, revision)
	if err != nil {
		return plugins.View{}, err
	}

	m := item.Manifest
	if a.Digest != item.Digest || !sameGrant(m.Permissions, a.Permissions) || !sameGrant(m.Network.Hosts, a.Hosts) {
		return plugins.View{}, plugins.ErrConflict
	}

	if !m.Valid() {
		return plugins.View{}, plugins.ErrInvalid
	}

	if _, err := s.modules.Read(id, item.Digest, item.ModuleDigest); err != nil {
		return plugins.View{}, err
	}

	if _, err := s.values(item); err != nil {
		return plugins.View{}, err
	}

	item.State = "enabled"

	return s.save(ctx, item)
}

func (s *PluginService) values(item plugins.Installation) (map[string]string, error) {
	values := make(map[string]string, len(item.Manifest.Settings))
	for _, field := range item.Manifest.Settings {
		value := item.Settings[field.Key]
		if ref := item.Secrets[field.Key]; ref != "" && field.Type == "secret" {
			secret, err := s.secrets.Get(ref)
			if err != nil {
				return nil, plugins.ErrUnavailable
			}

			value = secret
		}

		if value == "" && !field.Required {
			continue
		}

		if !field.Accepts(value) {
			return nil, plugins.ErrInvalid
		}

		values[field.Key] = value
	}

	return values, nil
}

// Disable withdraws grants, fences work and keeps configuration and private data.
func (s *PluginService) Disable(ctx context.Context, id, revision string) (plugins.View, error) {
	item, err := s.reviewed(ctx, id, revision)
	if err != nil {
		return plugins.View{}, err
	}

	item.State = "disabled"

	return s.save(ctx, item)
}

// Remove purges all versions of this plugin, queued work, storage and credentials.
func (s *PluginService) Remove(ctx context.Context, id, revision string) error {
	item, err := s.editable(ctx, id, revision)
	if err != nil {
		return err
	}

	dir, err := s.modules.Lock()
	if err != nil {
		return err
	}
	defer s.releaseSecrets(dir)

	if err := s.store.Remove(ctx, id, item.Generation); err != nil {
		return err
	}

	if err := s.modules.Remove(dir, id); err != nil {
		slog.Warn("could not remove plugin modules", "plugin", id)
	}

	return nil
}

// Activity returns sanitized execution outcomes, never event bodies or settings.
func (s *PluginService) Activity(ctx context.Context, id string, p pagination.Request) (pagination.Page[plugins.Run], error) {
	return s.store.Activity(ctx, id, p)
}

// Retry queues a confirmed failure for another attempt under current grants.
func (s *PluginService) Retry(ctx context.Context, id string, run int64, revision string) error {
	return s.store.Retry(ctx, id, run, revision)
}

// Resolve records an administrator's reconciliation without resending anything.
func (s *PluginService) Resolve(ctx context.Context, id string, run int64, revision string, delivered bool) error {
	return s.store.Resolve(ctx, id, run, revision, delivered)
}
