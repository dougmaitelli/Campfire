package plugins_test

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"campfire/internal/campfire/plugins"
	pluginruntime "campfire/internal/campfire/plugins/runtime"
)

const (
	pageEntry    = "ui/pages/view.html"
	pageManifest = `{"schema":1,"id":"example.pages","name":"Pages","api_version":1,"version":"1.0.0","permissions":["ui.pages"],"pages":[{"id":"map","name":"Map","location":"sidebar","entry":"ui/pages/view.html"},{"id":"players","name":"Players","location":"server","entry":"ui/pages/view.html"}]}`
)

func TestPluginPageLimit(t *testing.T) {
	m := plugins.Manifest{
		Schema: 1, APIVersion: 1, ID: "example.pages", Version: "1.0.0", Name: "Map",
		Permissions: []string{plugins.PermissionPages}, Pages: make([]plugins.Page, 9),
	}
	for i := range m.Pages {
		m.Pages[i] = plugins.Page{ID: fmt.Sprintf("view-%d", i), Name: "View", Location: "server", Entry: pageEntry}
	}

	if m.Valid() {
		t.Fatal("accepted more than eight pages")
	}

	m.Pages = m.Pages[:8]
	if !m.Valid() {
		t.Fatal("rejected eight distinct pages sharing an entry")
	}
}

func TestPluginPageOnlyAccess(t *testing.T) {
	m := plugins.Manifest{
		Schema: 1, APIVersion: 1, ID: "example.pages", Version: "1.0.0", Name: "Map",
		Permissions: []string{plugins.PermissionPages},
		Pages:       []plugins.Page{{ID: "map", Name: "Map", Location: "sidebar", Entry: pageEntry}},
	}

	for _, kind := range []string{"string", "secret"} {
		m.Settings = []plugins.Setting{{Key: "unused", Type: kind, Required: true}}
		if m.Valid() {
			t.Fatal("accepted a page-only setting", kind)
		}
	}

	m.Settings = nil
	m.Permissions = append(m.Permissions, plugins.PermissionServerRead, plugins.PermissionServerMetrics, plugins.PermissionServerGameState)

	if m.Valid() {
		t.Fatal("sidebar without a server tab requested server data")
	}

	m.Pages[0].Location = "server"
	if !m.Valid() {
		t.Fatal("server tab cannot request its supported reads")
	}

	for _, capability := range []string{
		plugins.PermissionServerSettings, plugins.PermissionServerPower, plugins.PermissionServerBackup,
		plugins.PermissionStorage, plugins.PermissionNotificationsSend, plugins.PermissionHTTP,
	} {
		candidate := m
		candidate.Permissions = append(m.Permissions, capability)

		if capability == plugins.PermissionHTTP {
			candidate.Network.Hosts = []string{"example.org"}
		}

		if candidate.Valid() {
			t.Fatal("accepted handler-only permission", capability)
		}

		candidate.Settings = []plugins.Setting{{Key: "credential", Type: "secret"}}
		candidate.Permissions = append(candidate.Permissions, "events.game")

		if !candidate.Valid() {
			t.Fatal("rejected event handler with pages", capability)
		}
	}
}

func TestPluginPageAdmission(t *testing.T) {
	reject := func(reason string, entries ...[2]string) {
		t.Helper()

		if _, err := plugins.Parse(t.Context(), pluginArchive(t, entries...), pluginruntime.ValidateModule); !errors.Is(err, plugins.ErrInvalid) {
			t.Errorf("accepted %s: %v", reason, err)
		}
	}

	manifest := [2]string{"manifest.json", pageManifest}
	module := [2]string{"plugin.wasm", testModule}
	entry := [2]string{pageEntry, "<main>Map</main>"}
	asset := [2]string{"ui/app.js", "run()"}

	reject("missing module", manifest, entry)
	reject("missing HTML", manifest, module, asset)
	reject("duplicate asset", manifest, module, entry, asset, asset)
	reject("undeclared HTML", manifest, module, entry, [2]string{"ui/extra.html", entry[1]})
	reject("invalid script encoding", manifest, module, entry, [2]string{"ui/app.js", "\xff"})
	reject("oversized HTML", manifest, module, [2]string{pageEntry, "<main>" + strings.Repeat("a", 256<<10)})
	reject("oversized asset", manifest, module, entry, [2]string{"ui/app.js", strings.Repeat("a", 1<<20+1)})

	for _, change := range [][2]string{
		{`"ui.pages"`, `"events.power"`}, {`"ui.pages"`, `"ui.pages","ui.pages"`},
		{`"players"`, `"map"`}, {`"players"`, `"_invalid"`}, {`"Players"`, `" "`},
		{`"sidebar"`, `"form"`}, {pageEntry, "ui/app.js"}, {pageEntry, "ui/../ui/pages/view.html"},
	} {
		invalid := strings.Replace(pageManifest, change[0], change[1], 1)
		reject("manifest with "+change[1], [2]string{"manifest.json", invalid}, module, entry, asset)
	}

	withoutPages := strings.Split(pageManifest, `,"pages":`)[0] + `}`
	reject("pages permission alone", [2]string{"manifest.json", strings.Replace(withoutPages, `"ui.pages"`, `"ui.pages","events.power"`, 1)}, module)
	reject("UI in non-page plugin", [2]string{"manifest.json", strings.Replace(withoutPages, "ui.pages", "events.power", 1)}, module, asset)

	for _, name := range []string{"ui/../app.js", "ui//app.js", "ui/.env.js", "ui/./app.js", `ui/a\b.js`, "ui/a%2fb.js", "ui/a?b.js", "ui/file.wasm", "ui/pages/view.html/extra.js"} {
		reject(name, manifest, module, entry, [2]string{name, "text"})
	}

	for _, markup := range []string{
		"<h1>\xff", "<h1>\x00", "not markup", `<base href="//bad.example">`, `<meta http-equiv="refresh" content="0;url=https://bad.example">`,
		`<iframe srcdoc="hello"></iframe>`, `<img srcset="//bad.example 1x">`, `<a href="javascript:alert()">`, `<form action="/api">`,
		`<script src="../../ui/app.js"></script>`, `<script src="/ui/app.js"></script>`, `<script src="../app.js?x"></script>`,
		`<script src="https&#58;//bad.example/app.js"></script>`, `<script src="missing.js" SRC="../app.js"></script>`,
		`<script src="missing.js"></script>`, `<img src="../app.js">`, `<link rel="stylesheet" href="../app.js">`,
	} {
		reject(markup, manifest, module, [2]string{pageEntry, markup}, asset)
	}

	many := make([][2]string, 3+64)
	many[0], many[1], many[2] = manifest, module, entry

	for i := range 64 {
		many[3+i] = [2]string{fmt.Sprintf("ui/%d.js", i), "1"}
	}

	reject("too many UI files", many...)

	large := strings.Repeat("a", 1<<20)
	reject("oversized UI", manifest, module, entry, [2]string{"ui/a.js", large}, [2]string{"ui/b.js", large}, [2]string{"ui/c.js", large}, [2]string{"ui/d.js", large})
	reject("repeated resource amplification", manifest, module, [2]string{pageEntry, strings.Repeat(`<script src="../app.js"></script>`, 3)}, [2]string{"ui/app.js", large})
}

func TestPluginPageDocument(t *testing.T) {
	const (
		inline = `<script>if (a < b && c > d) toast("&amp;");</script><style>p::after { content: "&" }</style>`
		links  = `<a href="#one&amp;two">Jump</a><area href="#top"><svg><use href="#icon"/></svg>`
		// HTML keeps the first attribute. The duplicate must not survive rewriting.
		markup = `<!doctype html><link rel="stylesheet" href="../styles/app.css"><link rel="preload" as="font" href="../font.woff2"><img src="./map.svg" alt="A &amp; B"/><script defer src="../scripts/app.js" SRC="https://bad.example"></script>` + links + inline
	)

	data := pluginArchive(t, [2]string{"manifest.json", pageManifest}, [2]string{"plugin.wasm", testModule}, [2]string{pageEntry, markup},
		[2]string{"ui/styles/app.css", "body{}"}, [2]string{"ui/font.woff2", "\x01\xff"}, [2]string{"ui/pages/map.svg", "<svg/>"}, [2]string{"ui/scripts/app.js", "run()"})

	pkg, err := plugins.Parse(t.Context(), data, pluginruntime.ValidateModule)
	if err != nil {
		t.Fatal(err)
	}

	store := plugins.ModuleStore{Directory: t.TempDir()}
	id, digest := pkg.Manifest.ID, pkg.Digest

	root, err := store.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	if _, created, err := store.Publish(root, pkg); err != nil || !created {
		t.Fatal("publish page plugin", err)
	}

	if _, created, err := store.Publish(root, pkg); err != nil || created {
		t.Fatal("reuse approved package", err)
	}

	doc, err := store.PageDocument(id, digest, pageEntry)
	if err != nil || !strings.HasSuffix(doc, inline) || strings.Contains(doc, "../") || strings.Contains(doc, "bad.example") || !strings.Contains(doc, `alt="A &amp; B"`) {
		t.Fatalf("bad page: %s, %v", doc, err)
	}

	if !strings.Contains(doc, `<a href="about:srcdoc#one&amp;two">Jump</a><area href="about:srcdoc#top"><svg><use href="#icon"/></svg>`) {
		t.Fatal("expected local navigation without changing SVG references", doc)
	}

	for mime, value := range map[string]string{"text/css": "body{}", "font/woff2": "\x01\xff", "image/svg+xml": "<svg/>", "text/javascript": "run()"} {
		if !strings.Contains(doc, `="data:`+mime+";base64,"+base64.StdEncoding.EncodeToString([]byte(value))+`"`) {
			t.Errorf("missing %s in %s", mime, doc)
		}
	}

	for _, entry := range []string{"plugin.wasm", "ui/scripts/app.js", "ui/pages/../pages/view.html"} {
		if _, err := store.PageDocument(id, digest, entry); !errors.Is(err, plugins.ErrModuleUnavailable) {
			t.Fatal("read undeclared document", entry, err)
		}
	}

	version := filepath.Join(store.Directory, id, digest)
	archive := filepath.Join(version, "package.zip")

	if err := store.VerifyPages(id, digest); err != nil {
		t.Fatal(err)
	}

	external := filepath.Join(t.TempDir(), "other.zip")
	if err := os.Rename(archive, external); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(external, archive); err != nil {
		t.Fatal(err)
	}

	rejectArchive := func(issue string) {
		t.Helper()

		if err := store.VerifyPages(id, digest); !errors.Is(err, plugins.ErrModuleUnavailable) {
			t.Fatal("verified archive with", issue, err)
		}

		if _, err := store.PageDocument(id, digest, pageEntry); !errors.Is(err, plugins.ErrModuleUnavailable) {
			t.Fatal("loaded page with", issue, err)
		}

		if _, created, err := store.Publish(root, pkg); !errors.Is(err, plugins.ErrModuleUnavailable) || created {
			t.Fatal("replaced archive with", issue, err)
		}

		if err := os.Remove(archive); err != nil {
			t.Fatal(err)
		}
	}

	rejectArchive("symlink")

	if err := os.WriteFile(archive, append(data, 'x'), 0400); err != nil {
		t.Fatal(err)
	}

	rejectArchive("changed bytes")

	if _, _, err := store.Publish(root, pkg); err != nil {
		t.Fatal("repair missing archive", err)
	}

	if err := store.VerifyPages(id, digest); err != nil {
		t.Fatal("repaired archive", err)
	}

	if err := store.RemoveVersion(root, id, digest); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(version); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("retained removed version", err)
	}

	data[0] ^= 1

	if _, _, err := store.Publish(root, pkg); !errors.Is(err, plugins.ErrInvalid) {
		t.Fatal("published changed upload", err)
	}
}
