package plugins

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// Page declares a sandboxed, bundled document and its navigation placement.
type Page struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Location string `json:"location"`
	Entry    string `json:"entry"`
}

const (
	maxPageFiles     = 64
	maxPageBytes     = 4 << 20
	maxAssetBytes    = 1 << 20
	maxHTMLBytes     = 256 << 10
	maxDocumentBytes = 4 << 20
)

var (
	pagePath = regexp.MustCompile(`^ui/([A-Za-z0-9_-][A-Za-z0-9._-]*/)*[A-Za-z0-9_-][A-Za-z0-9._-]*$`)
	pageRef  = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)
	pageMIME = map[string]string{
		".html": "text/html", ".css": "text/css", ".js": "text/javascript", ".mjs": "text/javascript",
		".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
		".webp": "image/webp", ".avif": "image/avif", ".svg": "image/svg+xml",
		".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	}
)

func validPagePath(name string) bool {
	return len(name) <= 240 && pagePath.MatchString(name) && pageMIME[path.Ext(name)] != ""
}

func (m Manifest) validPages() bool {
	if len(m.Pages) > 8 || m.Allows(PermissionPages) != (len(m.Pages) > 0) {
		return false
	}

	seen := make(map[string]bool, len(m.Pages))
	for _, p := range m.Pages {
		if seen[p.ID] || !actionID.MatchString(p.ID) || strings.TrimSpace(p.Name) == "" || !displayText(p.Name, 128) ||
			(p.Location != "sidebar" && p.Location != "server") || !validPagePath(p.Entry) || path.Ext(p.Entry) != ".html" {
			return false
		}

		seen[p.ID] = true
	}

	return true
}

// PageReadPermissions is the entire read surface of a server tab. It must
// never include settings, which are private to WebAssembly invocations.
func (m Manifest) PageReadPermissions() []string {
	var reads []string

	for _, permission := range m.Permissions {
		switch permission {
		case PermissionServerRead, PermissionServerMetrics, PermissionServerGameState:
			reads = append(reads, permission)
		}
	}

	return reads
}

// Without an event or action, no WebAssembly handler can use configuration
// or other capabilities. validPages already requires exactly one ui.pages.
func (m Manifest) validPageOnlyAccess() bool {
	if len(m.Pages) == 0 || len(m.Settings) != 0 {
		return false
	}

	if len(m.Permissions) == 1 {
		return true
	}

	return slices.ContainsFunc(m.Pages, func(p Page) bool { return p.Location == "server" }) &&
		len(m.Permissions) == 1+len(m.PageReadPermissions())
}

func (m Manifest) hasPageEntry(entry string) bool {
	return slices.ContainsFunc(m.Pages, func(p Page) bool { return p.Entry == entry })
}

func validPageFile(name string, data []byte, files map[string]*zip.File) bool {
	switch path.Ext(name) {
	case ".html":
		return pageMarkup(name, data, files, nil) == nil
	case ".js", ".mjs", ".css", ".svg":
		return utf8.Valid(data) && !bytes.ContainsRune(data, 0)
	}

	return true
}

// PageDocument returns only a declared document from the exact approved ZIP.
// The caller must authorize the page and supply the iframe sandbox and CSP.
func (s ModuleStore) PageDocument(id, digest, entry string) (string, error) {
	data, err := s.readArtifact(id, digest, archiveFile, digest)
	if err != nil {
		return "", err
	}

	files, manifest, err := packageFiles(data)
	if err != nil || manifest.ID != id || !manifest.hasPageEntry(entry) {
		return "", ErrModuleUnavailable
	}

	source, err := readMember(files[entry])
	if err != nil {
		return "", ErrModuleUnavailable
	}

	var out strings.Builder

	if pageMarkup(entry, source, files, &out) != nil {
		return "", ErrModuleUnavailable
	}

	return out.String(), nil
}

// pageMarkup checks the expanded size at admission without encoding assets.
// Rewrite bundled resources and local links, preserving inline script and
// style text byte-for-byte. This is not a script sanitizer.
func pageMarkup(entry string, source []byte, files map[string]*zip.File, out *strings.Builder) error {
	if !utf8.Valid(source) || bytes.ContainsRune(source, 0) {
		return ErrInvalid
	}

	z := html.NewTokenizer(bytes.NewReader(source))
	encoded := make(map[string][]byte)
	size := len(source)

	var (
		offset, copied int
		hasTag         bool
	)

	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			if !errors.Is(z.Err(), io.EOF) || !hasTag || offset != len(source) {
				return ErrInvalid
			}

			if out != nil {
				out.Write(source[copied:])
			}

			return nil
		}

		start := offset
		offset += len(z.Raw())

		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}

		hasTag = true
		tag := z.Token()

		index, err := resourceAttribute(tag)
		if err != nil {
			return err
		}

		if index < 0 {
			continue
		}

		attr := tag.Attr[index]
		if tag.Data == "a" || tag.Data == "area" {
			// A relative fragment in srcdoc resolves against the embedding
			// panel's URL. Keep navigation in this document without a <base>.
			tag.Attr[index].Val = "about:srcdoc" + attr.Val
			link := tag.String()

			size += len(link) - (offset - start)
			if size > maxDocumentBytes {
				return ErrInvalid
			}

			if out != nil {
				out.Write(source[copied:start])
				out.WriteString(link)

				copied = offset
			}

			continue
		}

		if !pageRef.MatchString(attr.Val) {
			return ErrInvalid
		}

		// Resolve from the UI root, so even a path that escapes and then
		// re-enters ui/ retains a leading ../ and fails ValidPath.
		rel := path.Join(path.Dir(strings.TrimPrefix(entry, "ui/")), attr.Val)
		asset := files["ui/"+rel]
		mime := pageMIME[path.Ext(rel)]

		if !fs.ValidPath(rel) || asset == nil || !acceptsResource(tag, mime) {
			return ErrInvalid
		}

		// Put the data URL last so the large base64 payload never needs to
		// pass through the HTML serializer or its escape buffer.
		tag.Attr = slices.Delete(tag.Attr, index, index+1)
		end := ">"

		if kind == html.SelfClosingTagToken {
			end = "/>"
		}

		prefix := strings.TrimSuffix(tag.String(), end) + " " + attr.Key + `="data:` + mime + ";base64,"
		size += len(prefix) + base64.StdEncoding.EncodedLen(int(asset.UncompressedSize64)) + 1 + len(end) - (offset - start)

		if size > maxDocumentBytes {
			return ErrInvalid
		}

		if out != nil {
			if _, ok := encoded[rel]; !ok {
				data, err := readMember(asset)
				if err != nil {
					return err
				}

				encoded[rel] = base64.StdEncoding.AppendEncode(nil, data)
			}

			out.Write(source[copied:start])
			out.WriteString(prefix)
			out.Write(encoded[rel])
			out.WriteByte('"')
			out.WriteString(end)

			copied = offset
		}
	}
}

func resourceAttribute(tag html.Token) (int, error) {
	switch tag.Data {
	case "base", "iframe", "frame", "object", "embed", "applet":
		return -1, ErrInvalid
	}

	index := -1

	for i, attr := range tag.Attr {
		switch attr.Key {
		case "http-equiv", "srcdoc", "srcset", "imagesrcset", "ping", "action", "formaction", "background", "manifest", "poster", "attributionsrc":
			return -1, ErrInvalid
		case "href", "xlink:href":
			if tag.Data == "link" {
				if attr.Key != "href" {
					return -1, ErrInvalid
				}
			} else if !strings.HasPrefix(attr.Val, "#") {
				return -1, ErrInvalid
			} else if tag.Data != "a" && tag.Data != "area" {
				continue
			}
		case "src":
			if tag.Data != "script" && tag.Data != "img" {
				return -1, ErrInvalid
			}
		default:
			continue
		}

		if index >= 0 {
			return -1, ErrInvalid
		}

		index = i
	}

	return index, nil
}

func acceptsResource(tag html.Token, mime string) bool {
	switch tag.Data {
	case "script":
		return mime == "text/javascript"
	case "img":
		return strings.HasPrefix(mime, "image/")
	}

	var rel, as string

	for _, attr := range tag.Attr {
		switch attr.Key {
		case "rel":
			rel = strings.ToLower(attr.Val)
		case "as":
			as = strings.ToLower(attr.Val)
		}
	}

	return rel == "stylesheet" && mime == "text/css" || rel == "icon" && strings.HasPrefix(mime, "image/") ||
		rel == "preload" && as == "font" && strings.HasPrefix(mime, "font/")
}
