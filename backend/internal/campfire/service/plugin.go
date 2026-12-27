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

	"gorm.io/gorm"
)

// PluginService coordinates package review, encrypted configuration and delivery.
// Generation checks serialize mutations across panel processes, including work
// already claimed while an administrator is changing a grant.
type PluginService struct {
	Updates   *PluginUpdateService
	store     *repository.PluginRepository
	secrets   secretstore.Store
	modules   plugins.ModuleStore
	lifecycle *ServerLifecycleService
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	mu        sync.Mutex
	active    map[string]context.CancelFunc
}

// NewPluginService does not read, instantiate or start any installed code.
func NewPluginService(db *gorm.DB, stateDir string, lifecycle *ServerLifecycleService) *PluginService {
	store := repository.NewPluginRepository(db)

	return &PluginService{
		Updates:   newPluginUpdateService(store),
		store:     store,
		lifecycle: lifecycle,
		active:    make(map[string]context.CancelFunc),
		secrets:   secretstore.Store{Directory: filepath.Join(stateDir, "plugin-secrets")},
		modules:   plugins.ModuleStore{Directory: filepath.Join(stateDir, "plugins")},
	}
}

func pluginView(item plugins.Installation) plugins.View {
	view := plugins.View{
		Manifest: item.Manifest, Digest: item.Digest, Revision: item.Generation, State: item.State, Error: item.Error,
		Settings: publicSettings(item), ConfiguredSecrets: slices.Sorted(maps.Keys(item.Secrets)), ServerIDs: item.ServerIDs,
		Failures: item.Failures, UpdatedAt: item.UpdatedAt,
	}
	if item.PreviousDigest != "" {
		view.PreviousManifest = &item.PreviousManifest
	}

	return view
}

// List returns lightweight inventory and live delivery status.
func (s *PluginService) List(ctx context.Context) ([]plugins.Summary, error) {
	return s.store.List(ctx)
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
				Manifest: p.Manifest, Digest: p.Digest, ModuleDigest: hash, State: plugins.Installed,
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

// Without a client precondition, start from the current installation. The
// repository still compares its generation at commit to catch racing writes.
func (s *PluginService) reviewed(ctx context.Context, id, revision string) (plugins.Installation, error) {
	item, err := s.store.Get(ctx, id)
	if err != nil {
		return plugins.Installation{}, err
	}

	if revision != "" && item.Generation != revision {
		return plugins.Installation{}, plugins.ErrRevision
	}

	return item, nil
}

func (s *PluginService) editable(ctx context.Context, id, revision string) (plugins.Installation, error) {
	item, err := s.reviewed(ctx, id, revision)
	if err != nil {
		return plugins.Installation{}, err
	}

	if item.State == plugins.Enabled {
		return plugins.Installation{}, plugins.ErrConflict
	}

	return item, nil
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

	if err := s.verifyPackage(m, item.PreviousDigest, item.PreviousModuleDigest); err != nil {
		return plugins.View{}, err
	}

	return s.save(ctx, replacePlugin(item, m, item.PreviousDigest, item.PreviousModuleDigest))
}

func replacePlugin(item plugins.Installation, m plugins.Manifest, digest, hash string) plugins.Installation {
	old := item.Manifest
	item.PreviousManifest, item.PreviousDigest, item.PreviousModuleDigest = old, item.Digest, item.ModuleDigest
	item.Manifest, item.Digest, item.ModuleDigest, item.State = m, digest, hash, plugins.Disabled
	item.ApprovedBy = 0
	previous := item.Secrets
	item.Secrets = make(map[string]string)
	settings := make(map[string]string)

	// A client registration belongs to one exact issuer, including its path.
	// Exclude its fields from migration without changing the retained manifest.
	if old.AuthProvider != nil && m.AuthProvider != nil && old.AuthProvider.Issuer != m.AuthProvider.Issuer {
		old.AuthProvider = nil
	}

	oldFields := configurationFields(old)
	for _, field := range configurationFields(m) {
		if !slices.ContainsFunc(oldFields, func(f plugins.Setting) bool { return f.Key == field.Key && f.Type == field.Type }) {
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

func (s *PluginService) verifyPackage(m plugins.Manifest, digest, moduleDigest string) error {
	if _, err := s.modules.Read(m.ID, digest, moduleDigest); err != nil {
		return err
	}

	if len(m.Pages) > 0 {
		return s.modules.VerifyPages(m.ID, digest)
	}

	return nil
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

	if m.AllowsServerActions() || m.AuthProvider != nil {
		actor, _ := ctx.Value(actorKey{}).(Principal)
		if !actor.CanManagePlugins() {
			return plugins.View{}, repository.ErrAccessDenied
		}

		item.ApprovedBy = actor.UserID
	}

	if err := s.verifyPackage(m, item.Digest, item.ModuleDigest); err != nil {
		return plugins.View{}, err
	}

	for _, field := range configurationFields(m) {
		if _, err := s.settingValue(item, field); err != nil {
			return plugins.View{}, err
		}
	}

	item.State = plugins.Enabled

	return s.save(ctx, item)
}

// Disable withdraws grants, fences work and keeps configuration and private data.
func (s *PluginService) Disable(ctx context.Context, id, revision string) (plugins.View, error) {
	item, err := s.reviewed(ctx, id, revision)
	if err != nil {
		return plugins.View{}, err
	}

	item.State = plugins.Disabled
	item.ApprovedBy = 0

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

// Actions lists reviewed actions available for the selected server.
func (s *PluginService) Actions(ctx context.Context, server string) ([]repository.PluginActions, error) {
	return s.store.Actions(ctx, server)
}

// ManualActions lists only actions the caller can invoke directly on this server.
func (s *PluginService) ManualActions(ctx context.Context, principal Principal, server string) ([]repository.ManualPluginActions, error) {
	if !principal.ownSession() {
		return nil, repository.ErrAccessDenied
	}

	return s.store.ManualActions(ctx, server, principal.UserID)
}

// RunAction queues a single manual invocation and returns its invocation ID.
func (s *PluginService) RunAction(ctx context.Context, principal Principal, id, revision, server, action string) (string, error) {
	if !principal.ownSession() {
		return "", repository.ErrAccessDenied
	}

	return s.store.RunAction(ctx, id, revision, server, action, principal.UserID)
}

// Activity returns sanitized execution outcomes, never event bodies or settings.
func (s *PluginService) Activity(ctx context.Context, id string, p pagination.Request) (pagination.Page[plugins.Run], error) {
	return s.store.Activity(ctx, id, p)
}

// Retry queues an eligible failure for another attempt under current grants.
func (s *PluginService) Retry(ctx context.Context, id string, run int64, revision string) error {
	return s.store.Retry(ctx, id, run, revision)
}
