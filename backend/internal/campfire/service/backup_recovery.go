package service

import (
	"context"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/serverview"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
	"campfire/internal/shared/validation"
)

// BackupRecoveryService manages account-bound uploads and provisions their recovery targets.
type BackupRecoveryService struct {
	Sessions *BackupImports
	Backups  *BackupService
	Embers   *EmberService
	Servers  *ServerService
	Access   *AccessService
}

// BackupImportPreview is the editor-safe view of an inspected backup.
type BackupImportPreview struct {
	Token         string                    `json:"token"`
	BackupID      string                    `json:"backup_id,omitempty"`
	Mode          model.BackupMode          `json:"mode"`
	Configuration model.ServerConfiguration `json:"configuration"`
	Ember         model.Ember               `json:"ember"`
	ImportEmber   bool                      `json:"import_ember"`
}

// BackupImportInput describes a browser upload, optionally bound to an existing server.
type BackupImportInput struct {
	ServerID  string `json:"server_id"`
	Size      int64  `json:"size"`
	Name      string `json:"name"`
	StoreOnly bool   `json:"store_only"`
}

// BackupImportAccess ties the receipt owner to the current request's credentials.
// Refresh runs under the upload lock, not when the request first arrives.
type BackupImportAccess struct {
	Owner           int64
	Refresh         func() (Principal, error)
	AuthorizeSource func(string) error
}

func (a BackupImportAccess) principal() (Principal, error) {
	if a.Refresh == nil {
		return Principal{}, repository.ErrAccessDenied
	}

	principal, err := a.Refresh()
	if err != nil {
		return Principal{}, err
	}

	if principal.UserID != a.Owner {
		return Principal{}, repository.ErrAccessDenied
	}

	return principal, nil
}

func (s *BackupRecoveryService) uploadsEnabled() bool {
	return s != nil && s.Sessions != nil && s.Backups != nil && s.Backups.Lifecycle != nil
}

func (s *BackupRecoveryService) authorizeUpload(ctx context.Context, principal Principal, target string) error {
	if s == nil || s.Backups == nil {
		return ErrDeploymentUnavailable
	}

	if target == "" {
		if principal.Allows(accessperm.ServersCreate) {
			return nil
		}

		return repository.ErrAccessDenied
	}

	actions, err := s.Access.ServerPermissions(ctx, principal, target)
	if err != nil {
		return err
	}

	if !slices.Contains(actions, accessperm.ServerBackupsCreate) {
		return repository.ErrAccessDenied
	}

	return nil
}

// Begin validates the destination and reserves the upload before returning its token.
func (s *BackupRecoveryService) Begin(ctx context.Context, principal Principal, input BackupImportInput) (string, error) {
	if input.StoreOnly && input.ServerID != "" {
		return "", repository.ErrAccessInput
	}

	if !s.uploadsEnabled() {
		return "", ErrDeploymentUnavailable
	}

	if err := s.authorizeUpload(ctx, principal, input.ServerID); err != nil {
		return "", err
	}

	input.Name = strings.TrimSpace(input.Name)
	if !utf8.ValidString(input.Name) || utf8.RuneCountInString(input.Name) > limits.ResourceNameLength || strings.ContainsFunc(input.Name, unicode.IsControl) {
		return "", repository.ErrAccessInput
	}

	token, err := s.Sessions.Begin(principal.UserID, input.ServerID, input.Size, s.Backups.Lifecycle.UploadLimit())
	if err != nil {
		return "", err
	}

	err = s.Sessions.With(principal.UserID, token, func(upload *BackupUpload) error {
		upload.OriginalName = input.Name
		upload.LibraryOnly = input.StoreOnly

		return nil
	})
	if err != nil {
		s.Sessions.Cancel(principal.UserID, token)
		return "", err
	}

	return token, nil
}

// Chunk rechecks access to the receipt's current target before appending bytes.
func (s *BackupRecoveryService) Chunk(ctx context.Context, access BackupImportAccess, token string, offset int64, data []byte) error {
	if !s.uploadsEnabled() {
		return ErrDeploymentUnavailable
	}

	return s.Sessions.With(access.Owner, token, func(upload *BackupUpload) error {
		principal, err := access.principal()
		if err != nil {
			return err
		}

		if err := s.authorizeUpload(ctx, principal, upload.Target); err != nil {
			return err
		}

		return upload.Chunk(offset, data)
	})
}

// Publish authorizes each delivery step, including retries of a completed receipt.
func (s *BackupRecoveryService) Publish(ctx context.Context, access BackupImportAccess, token, id string) (string, error) {
	if !s.uploadsEnabled() {
		return "", ErrDeploymentUnavailable
	}

	var name string

	err := s.Sessions.With(access.Owner, token, func(upload *BackupUpload) error {
		authorize := func() error {
			principal, err := access.principal()
			if err != nil {
				return err
			}

			if err := upload.authorizeSource(access.AuthorizeSource); err != nil {
				return err
			}

			return s.authorizeUpload(ctx, principal, id)
		}
		if err := upload.Publish(ctx, s.Backups.Lifecycle, s.Backups, id, authorize); err != nil {
			return err
		}

		name = upload.Name

		return nil
	})

	return name, err
}

// A prepared receipt identifies a source, but is never itself a grant to read it.
func (u *BackupUpload) authorizeSource(authorize func(string) error) error {
	if !u.FromLibrary {
		return nil
	}

	if authorize == nil {
		return repository.ErrAccessDenied
	}

	return authorize(u.BackupID)
}

func (s *BackupRecoveryService) matchEmber(ctx context.Context, source model.Ember) (model.Ember, bool, error) {
	embers, err := s.Embers.List(ctx)
	if err != nil {
		return model.Ember{}, false, err
	}

	hash := model.EmberHash(source)
	for _, ember := range embers {
		if model.EmberHash(ember) == hash {
			return ember, false, nil
		}
	}

	return source, true, nil
}

func recoveryRestriction(principal Principal, ember model.Ember, missing bool, configuration model.ServerConfiguration) error {
	if principal.Allows(accessperm.EmbersManage) {
		return nil
	}

	if missing {
		return validation.New("backup.import.ember_required")
	}

	for _, variable := range ember.Variables {
		if value, exists := configuration.Variables[variable.Name]; variable.Hidden && exists && value != variable.Default {
			return validation.New("backup.import.hidden_overrides")
		}
	}

	return nil
}

// Preview inspects the receipt and retains untargeted archives even if they cannot be used to create a server.
func (s *BackupRecoveryService) Preview(ctx context.Context, principal Principal, token string, authorizeSource func(string) error) (BackupImportPreview, error) {
	var preview BackupImportPreview
	if s == nil || s.Sessions == nil {
		return preview, ErrDeploymentUnavailable
	}

	err := s.Sessions.With(principal.UserID, token, func(upload *BackupUpload) error {
		if err := s.authorizeUpload(ctx, principal, upload.Target); err != nil {
			return err
		}

		if err := upload.authorizeSource(authorizeSource); err != nil {
			return err
		}

		if err := upload.Inspect(ctx); err != nil {
			return err
		}
		// Existing-server uploads stay temporary until published to that server's Spark.
		if upload.Target == "" {
			if _, err := upload.Store(ctx, s.Backups); err != nil {
				return err
			}
		}

		definition := upload.Manifest.Definition

		ember, missing, err := s.matchEmber(ctx, definition.Ember)
		if err != nil {
			return err
		}

		configuration := definition.Configuration
		if upload.Target == "" && !upload.LibraryOnly {
			if err := recoveryRestriction(principal, ember, missing, configuration); err != nil {
				return model.FileProblem(model.FileInvalid, err)
			}
		}

		configuration.EmberID = ember.ID

		configuration.Variables = maps.Clone(configuration.Variables)
		for _, variable := range ember.Variables {
			if variable.Hidden {
				delete(configuration.Variables, variable.Name)
			}
		}

		preview = BackupImportPreview{Token: token, BackupID: upload.BackupID, Mode: upload.Manifest.Mode, Configuration: configuration, Ember: serverview.EditorEmber(ember), ImportEmber: missing}

		return nil
	})

	return preview, err
}

// CreateServer rechecks archive access before creating a server or returning the result of an earlier attempt.
func (s *BackupRecoveryService) CreateServer(ctx context.Context, principal Principal, token string, input model.ServerConfiguration, requestedOwner int64, allocate []int, authorizeSource func(string) error) (model.Server, error) {
	var server model.Server
	if s == nil || s.Sessions == nil {
		return server, ErrDeploymentUnavailable
	}

	err := s.Sessions.With(principal.UserID, token, func(upload *BackupUpload) error {
		if err := upload.authorizeSource(authorizeSource); err != nil {
			return err
		}

		if upload.createdServer != "" {
			var err error

			server, err = s.Servers.Get(ctx, upload.createdServer)

			return err
		}

		definition := upload.Manifest.Definition
		if upload.Target != "" || definition == nil {
			return repository.ErrAccessDenied
		}

		ember, missing, err := s.matchEmber(ctx, definition.Ember)
		if err != nil {
			return err
		}

		if recoveryRestriction(principal, ember, missing, definition.Configuration) != nil {
			return repository.ErrAccessDenied
		}

		if missing {
			ember, err = s.Embers.Import(ctx, definition.Ember)
			if err != nil {
				return err
			}
		}

		input.EmberID = ember.ID

		input.Variables = maps.Clone(input.Variables)
		for _, variable := range ember.Variables {
			if !variable.Hidden {
				continue
			}

			original := definition.Configuration.Variables[variable.Name]
			if supplied, ok := input.Variables[variable.Name]; ok && supplied != original {
				return repository.ErrAccessDenied
			}

			if input.Variables == nil {
				input.Variables = make(map[string]string)
			}

			input.Variables[variable.Name] = original
		}

		owner, err := s.Access.ServerCreationOwner(ctx, principal, requestedOwner, input.SparkID)
		if err != nil {
			return err
		}

		server, err = s.Servers.CreateOwned(ctx, input, owner, allocate...)
		if err == nil {
			upload.createdServer, upload.Target = server.ID, server.ID
		}

		return err
	})

	return server, err
}
