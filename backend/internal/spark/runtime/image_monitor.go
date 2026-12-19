package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"campfire/internal/shared/model"
)

// RegistryImage keeps identities in separate namespaces. Classic Docker uses
// config IDs, whereas containerd can expose an entire index as the image ID.
type RegistryImage struct {
	ID               string
	manifest, config string
}

func (local RegistryImage) different(remote RegistryImage) bool {
	same, err := local.samePlatform(remote)
	return err == nil && !same
}

func (local RegistryImage) samePlatform(remote RegistryImage) (bool, error) {
	if local.ID == "" {
		return false, errImageMetadata
	}

	if local.ID == remote.ID {
		return true, nil
	}

	if local.config != "" && remote.config != "" {
		return local.config == remote.config, nil
	}

	if local.manifest != "" && remote.manifest != "" {
		return local.manifest == remote.manifest, nil
	}
	// Injected single-platform hosts already supply comparable immutable IDs.
	if remote.ID != "" && local.manifest == "" && local.config == "" && remote.manifest == "" && remote.config == "" {
		return false, nil
	}

	return false, errImageMetadata
}

type registryInspector interface {
	RegistryImage(context.Context, string) (RegistryImage, error)
}

type platformInspector interface {
	PlatformImage(context.Context, string) (RegistryImage, error)
}

func (m *Manager) runtimeUpdateAvailable(d model.Deployment, e *entry, status model.RuntimeStatus) bool {
	ref := d.Configuration.Image
	_, supported := m.hostProvider().(registryInspector)
	stable := !status.Busy && (status.State == model.RuntimeStateRunning || status.State == model.RuntimeStateStopped)

	active := supported && status.CanUpdateRuntime && (stable || powerTransition(status.State)) &&
		e.RuntimeImageID != "" && !strings.Contains(ref, "@") && !dockerImageID.MatchString(ref)
	if active {
		ref = ImageKey(ref)
		active = ImageKey(e.RuntimeImageRef) == ref
	}

	local, remote := m.images.track(d.ServerID, ref, active, time.Now())
	if _, ok := m.hostProvider().(platformInspector); !ok {
		local = RegistryImage{ID: e.RuntimeImageID}
	}

	return local.ID == e.RuntimeImageID && local.different(remote)
}

func (m *Manager) registryImage(ctx context.Context, ref string) (RegistryImage, error) {
	inspector, ok := m.hostProvider().(registryInspector)
	if !ok {
		return RegistryImage{}, errImageMetadata
	}

	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	return inspector.RegistryImage(ctx, ref)
}

// Read only immutable local metadata, never on a status request. Cache it for
// the life of the selection, not for every poll of the remote tag.
func (m *Manager) installedRuntimeImage(server, _ string) RegistryImage {
	m.mu.Lock()
	e := m.entries[server]
	m.mu.Unlock()

	if e == nil || !e.mu.TryLock() {
		return RegistryImage{}
	}
	id, cached := e.RuntimeImageID, e.platformImage
	e.mu.Unlock()

	if cached.ID == id || id == "" {
		return cached
	}

	image, err := m.localImage(m.ctx, id)
	if err != nil {
		return RegistryImage{}
	}

	e.mu.Lock()
	if e.RuntimeImageID == id {
		e.platformImage = image
	}
	e.mu.Unlock()

	return image
}

func (m *Manager) localImage(ctx context.Context, id string) (RegistryImage, error) {
	if inspector, ok := m.hostProvider().(platformInspector); ok {
		return inspector.PlatformImage(ctx, id)
	}

	return RegistryImage{ID: id}, nil
}

func (m *Manager) publishImage(ctx context.Context, ref, id string) {
	key := ImageKey(ref)

	image, err := m.localImage(ctx, id)
	if err != nil {
		m.images.invalidate(key)
		return
	}

	m.images.publish(key, image, time.Now())
}

func (m *Manager) samePlatformImage(ctx context.Context, old, next string) (bool, error) {
	previous, err := m.localImage(ctx, old)
	if err != nil {
		return false, err
	}

	current, err := m.localImage(ctx, next)
	if err != nil {
		return false, err
	}

	if previous.ID != old || current.ID != next {
		return false, errImageMetadata
	}

	return previous.samePlatform(current)
}

type imagePlatform struct{ OS, Architecture, Variant string }

func (p imagePlatform) native() bool {
	return p.OS == runtime.GOOS && p.Architecture == runtime.GOARCH &&
		(p.Variant == "" || p.Architecture == "arm64" && p.Variant == "v8" || p.Architecture == "amd64" && p.Variant == "v1")
}

var errImageMetadata = errors.New("Docker platform image metadata unavailable")

func dockerMetadata(ctx context.Context, client *http.Client, path string, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return err
	}

	response, err := client.Do(req)
	if err != nil {
		return errImageMetadata
	}

	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(result) != nil {
		return errImageMetadata
	}

	return nil
}

// PlatformImage asks Engine for the local manifests without reading layers.
func (Docker) PlatformImage(ctx context.Context, id string) (RegistryImage, error) {
	client, err := dockerHTTPClient(3 * time.Second)
	if err != nil {
		return RegistryImage{}, err
	}

	return localPlatformImage(ctx, client, id)
}

func localPlatformImage(ctx context.Context, client *http.Client, id string) (RegistryImage, error) {
	var metadata struct {
		ID         string
		Descriptor *struct{ Digest, MediaType string }
		Manifests  []struct {
			ID        string
			Available bool
			ImageData *struct{ Platform imagePlatform }
		}
	}
	if err := dockerMetadata(ctx, client, "/images/"+url.PathEscape(id)+"/json?manifests=true", &metadata); err != nil || metadata.ID != id || !dockerImageID.MatchString(id) {
		return RegistryImage{}, errImageMetadata
	}

	if metadata.Descriptor == nil {
		return RegistryImage{ID: id, config: id}, nil
	}

	if metadata.Descriptor.Digest != id {
		return RegistryImage{}, errImageMetadata
	}

	var digest string

	for _, item := range metadata.Manifests {
		if item.Available && item.ImageData != nil && item.ImageData.Platform.native() {
			if digest != "" || item.ID == "" {
				return RegistryImage{}, errImageMetadata
			}

			digest = item.ID
		}
	}

	if len(metadata.Manifests) == 0 && singleManifest(metadata.Descriptor.MediaType) {
		digest = id
	}

	if !dockerImageID.MatchString(digest) {
		return RegistryImage{}, errImageMetadata
	}

	return RegistryImage{ID: id, manifest: digest}, nil
}

func singleManifest(media string) bool {
	return media == "application/vnd.oci.image.manifest.v1+json" || media == "application/vnd.docker.distribution.manifest.v2+json"
}

// RegistryImage resolves an immutable digest before asking for any additional
// metadata. Never compare an uncached index digest with a local image ID.
func (d Docker) RegistryImage(ctx context.Context, ref string) (RegistryImage, error) {
	client, err := dockerHTTPClient(15 * time.Second)
	if err != nil {
		return RegistryImage{}, err
	}

	return resolveRegistryImage(ctx, client, dockerHost{d}, ref)
}

func resolveRegistryImage(ctx context.Context, client *http.Client, host dockerHost, ref string) (RegistryImage, error) {
	var metadata struct {
		Descriptor struct{ Digest, MediaType string }
	}
	if err := dockerMetadata(ctx, client, "/distribution/"+url.PathEscape(ref)+"/json", &metadata); err != nil || !dockerImageID.MatchString(metadata.Descriptor.Digest) {
		return RegistryImage{}, errImageMetadata
	}

	repository := ref
	if colon := strings.LastIndexByte(ref, ':'); colon > strings.LastIndexByte(ref, '/') {
		repository = ref[:colon]
	}

	immutable := repository + "@" + metadata.Descriptor.Digest

	id, found, err := host.LookupImage(ctx, immutable)
	if err != nil {
		return RegistryImage{}, err
	}

	if found {
		return localPlatformImage(ctx, client, id)
	}

	// The Engine distribution endpoint does not expose child digests or
	// config IDs. Ask Docker's registry client for metadata only on a miss.
	var output commandMetadata
	if d, ok := host.Executor.(interface {
		runTo(context.Context, io.Reader, io.Writer, ...string) error
	}); ok {
		err = d.runTo(ctx, nil, &output, "manifest", "inspect", "--verbose", immutable)
	} else {
		var text string

		text, err = host.Run(ctx, nil, "manifest", "inspect", "--verbose", immutable)
		if err == nil {
			_, err = io.WriteString(&output, text)
		}
	}

	if err != nil {
		return RegistryImage{}, errImageMetadata
	}

	return platformManifest(output.data.Bytes(), metadata.Descriptor.Digest)
}

func platformManifest(data []byte, digest string) (RegistryImage, error) {
	type manifest struct{ Config struct{ Digest string } }

	type item struct {
		Descriptor struct {
			Digest   string
			Platform imagePlatform
		}
		SchemaV2Manifest, OCIManifest *manifest
	}

	data = bytes.TrimSpace(data)

	var selected item
	if len(data) > 0 && data[0] == '[' {
		var list []item
		if json.Unmarshal(data, &list) != nil {
			return RegistryImage{}, errImageMetadata
		}

		for _, candidate := range list {
			if candidate.Descriptor.Platform.native() {
				if selected.Descriptor.Digest != "" || candidate.Descriptor.Digest == "" {
					return RegistryImage{}, errImageMetadata
				}

				selected = candidate
			}
		}
	} else if json.Unmarshal(data, &selected) != nil || selected.Descriptor.Digest != digest || !selected.Descriptor.Platform.native() {
		return RegistryImage{}, errImageMetadata
	}

	body := selected.OCIManifest
	if body == nil {
		body = selected.SchemaV2Manifest
	}

	if body == nil || !dockerImageID.MatchString(body.Config.Digest) || !dockerImageID.MatchString(selected.Descriptor.Digest) {
		return RegistryImage{}, errImageMetadata
	}

	return RegistryImage{manifest: selected.Descriptor.Digest, config: body.Config.Digest}, nil
}
