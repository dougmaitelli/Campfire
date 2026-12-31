package backuparchive

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"testing"

	"campfire/internal/shared/model"
)

func portableFixture() Manifest {
	ember := model.Ember{ID: "test-ember", Schema: 1, Name: "Test game", Images: map[string]string{"default": "alpine:latest"}, Startup: "./server", WorkDir: "/home/container", User: "1000:1000", Variables: []model.Variable{{Name: "TOKEN", Default: "default", Hidden: true, Editable: true}}}
	server := model.Server{ServerConfiguration: model.ServerConfiguration{Name: "Test server", SparkID: "source-spark", EmberID: ember.ID, Image: "alpine:latest", Variables: map[string]string{"TOKEN": "private-token"}, CPULimit: 1, MemoryMB: 1024, Ports: []model.ServerPort{{BindIP: "0.0.0.0", HostPort: 1234, ContainerPort: 1234, Protocol: model.NetworkUDP}}}}

	return Manifest{Format: Format, BackupOptions: model.BackupOptions{Mode: model.BackupModeFull, Definition: model.NewBackupDefinition(server, ember)}}
}

func archiveFixture(t *testing.T, manifest Manifest, headers ...*tar.Header) []byte {
	t.Helper()

	var data bytes.Buffer

	compressed := gzip.NewWriter(&data)
	archive := tar.NewWriter(compressed)

	metadata, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}

	if err := archive.WriteHeader(&tar.Header{Name: model.BackupMetadataName, Typeflag: tar.TypeReg, Size: int64(len(metadata)), Mode: 0600}); err != nil {
		t.Fatal(err)
	}

	if _, err := archive.Write(metadata); err != nil {
		t.Fatal(err)
	}

	for _, header := range headers {
		if err := archive.WriteHeader(header); err != nil {
			t.Fatal(err)
		}

		if header.Size != 0 {
			if _, err := archive.Write(make([]byte, header.Size)); err != nil {
				t.Fatal(err)
			}
		}
	}

	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}

	return data.Bytes()
}

func TestInspectLimitedBoundsCumulativeExpandedBytes(t *testing.T) {
	data := archiveFixture(t, portableFixture(),
		&tar.Header{Name: "world/a", Typeflag: tar.TypeReg, Size: 2},
		&tar.Header{Name: "world/b", Typeflag: tar.TypeReg, Size: 3})
	if _, err := inspectLimited(t.Context(), bytes.NewReader(data), 5); err != nil {
		t.Fatalf("archive at exact expanded limit: %v", err)
	}

	if _, err := inspectLimited(t.Context(), bytes.NewReader(data), 4); err == nil {
		t.Fatal("accepted two individually small files exceeding their cumulative expanded budget")
	}
}

func TestPortableEmberURLsUseCanonicalNames(t *testing.T) {
	manifest := portableFixture()
	manifest.Definition.Ember.ArtURL = "/game.svg"
	manifest.Definition.Ember.UpdateURL = "https://example.org/game.json"
	manifest.EmberRevision = model.EmberHash(manifest.Definition.Ember)

	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}

	var panel struct {
		Definition struct {
			Ember map[string]json.RawMessage `json:"ember"`
		} `json:"definition"`
	}
	if err := json.Unmarshal(data, &panel); err != nil {
		t.Fatal(err)
	}

	fields := panel.Definition.Ember
	if string(fields["art_url"]) != `"/game.svg"` || string(fields["update_url"]) != `"https://example.org/game.json"` || fields["artUrl"] != nil || fields["updateUrl"] != nil {
		t.Fatal("portable archive must use the current Ember URL fields")
	}

	read, err := Decode(bytes.NewReader(data), &tar.Header{Typeflag: tar.TypeReg, Size: int64(len(data))})
	if err != nil || read.Definition.Ember.UpdateURL != manifest.Definition.Ember.UpdateURL || model.EmberHash(read.Definition.Ember) != manifest.EmberRevision {
		t.Fatal("archive lost metadata or changed revision", err)
	}
}

func TestPortableEmberWithRetiredFieldsRemainsRestorable(t *testing.T) {
	const metadata = `{
		"format":2,"mode":"full",
		"definition":{
			"ember":{
				"id":"game","schema":1,"name":"Game","artUrl":"/logo.svg","updateUrl":"https://example.org/game.json",
				"images":{"default":"alpine:3.22"},"startup":"sleep 60","work_dir":"/data","user":"1000",
				"readiness":{"strip_ansi":true,"any":[{"value":"Ready"}]},
				"configs":[{"path":"config.json","parser":"json","strings":true,"values":{"port":"1234"}}]
			},
			"configuration":{"ember_id":"game","image":"alpine:3.22","cpu_limit":1,"memory_mb":1024}
		}
	}`

	read, err := Decode(bytes.NewBufferString(metadata), &tar.Header{Typeflag: tar.TypeReg, Size: int64(len(metadata))})
	if err != nil {
		t.Fatal("historical portable archive rejected", err)
	}

	ember := read.Definition.Ember
	if ember.ArtURL != "/logo.svg" || ember.UpdateURL != "https://example.org/game.json" || ember.Readiness == nil || len(ember.Readiness.Any) != 1 || ember.Readiness.Any[0].Value != "Ready" || len(ember.Configs) != 1 || ember.Configs[0].Values["port"] != "1234" {
		t.Fatal("historical archive lost URLs or runtime settings")
	}
}

func TestPortableDefinitionRetainsSecretsAndExcludesPlacement(t *testing.T) {
	manifest := portableFixture()
	data := archiveFixture(t, manifest, &tar.Header{Name: "world.dat", Typeflag: tar.TypeReg, Mode: 0444})

	read, err := Inspect(t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	configuration := read.Definition.Configuration
	if configuration.Variables["TOKEN"] != "private-token" || configuration.SparkID != "" || len(configuration.Ports) != 0 {
		t.Fatal("portable configuration lost credentials or retained placement")
	}
}

func TestPortableImportRejectsUnsafeOrInconsistentArchives(t *testing.T) {
	for _, name := range []string{"../outside", "/absolute", "world/../../outside", "world/.campfire-build-stage/save", model.BackupMetadataName, model.BackupMetadataName + "/child"} {
		t.Run(name, func(t *testing.T) {
			if _, err := Inspect(t.Context(), bytes.NewReader(archiveFixture(t, portableFixture(), &tar.Header{Name: name, Typeflag: tar.TypeReg}))); err == nil {
				t.Fatal("accepted unsafe entry")
			}
		})
	}

	manifest := portableFixture()
	for _, kind := range []byte{tar.TypeSymlink, tar.TypeLink, tar.TypeFifo} {
		if _, err := Inspect(t.Context(), bytes.NewReader(archiveFixture(t, manifest, &tar.Header{Name: "link", Typeflag: kind, Linkname: "outside"}))); err == nil {
			t.Fatal("accepted link or special entry")
		}
	}

	data := archiveFixture(t, manifest, &tar.Header{Name: "world", Typeflag: tar.TypeReg}, &tar.Header{Name: "world", Typeflag: tar.TypeReg})
	if _, err := Inspect(t.Context(), bytes.NewReader(data)); err == nil {
		t.Fatal("accepted duplicate entry")
	}

	data = archiveFixture(t, manifest)

	data[len(data)-5] ^= 0xff
	if _, err := Inspect(t.Context(), bytes.NewReader(data)); err == nil {
		t.Fatal("accepted corrupt checksum")
	}

	manifest.Format = 1
	if _, err := Inspect(t.Context(), bytes.NewReader(archiveFixture(t, manifest))); err == nil {
		t.Fatal("accepted nonportable format")
	}

	manifest = portableFixture()

	manifest.Mode, manifest.Paths = model.BackupModeSavedata, []model.SavedataPath{{Path: "world", Required: true}}
	if _, err := Inspect(t.Context(), bytes.NewReader(archiveFixture(t, manifest, &tar.Header{Name: "server.bin", Typeflag: tar.TypeReg}))); err == nil {
		t.Fatal("accepted data outside selected paths")
	}

	if _, err := Inspect(t.Context(), bytes.NewReader(archiveFixture(t, manifest))); err == nil {
		t.Fatal("accepted missing required save data")
	}

	manifest.Paths = append(manifest.Paths, model.SavedataPath{Path: "worlds"})
	if _, err := Inspect(t.Context(), bytes.NewReader(archiveFixture(t, manifest, &tar.Header{Name: "worlds/save.dat", Typeflag: tar.TypeReg}))); err == nil {
		t.Fatal("a similarly named directory satisfied a missing required root")
	}
}
