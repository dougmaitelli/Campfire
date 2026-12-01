// Command generate compiles bundled manifests with the mounted theme loader.
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"campfire/internal/campfire/themes"
)

func stylesheet(dir string) (string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return "", err
	}

	entries := themes.LoadDirectory(dir).Entries()
	if len(entries) == 0 || len(entries) != len(files) {
		return "", fmt.Errorf("not all bundled manifests in %s loaded", dir)
	}

	var out strings.Builder
	out.WriteString("/* Generated from builtins/*.json. Run go generate ./internal/campfire/themes from backend/. */\n")

	for _, e := range entries {
		if e.File != e.Base+".json" {
			return "", fmt.Errorf("%s must describe its own built-in base", e.File)
		}

		if e.Base == "campfire" {
			out.WriteString(":root {\n")
		} else {
			fmt.Fprintf(&out, ":root[data-theme=\"%s\"] {\n", e.Base)
		}

		keys := make([]string, 0, len(e.Tokens))
		for k := range e.Tokens {
			keys = append(keys, k)
		}

		slices.Sort(keys)

		for _, k := range keys {
			fmt.Fprintf(&out, "  --%s: %s;\n", k, e.Tokens[k])
		}

		out.WriteString("}\n")
	}

	return out.String(), nil
}

func main() {
	root := "../../../../web/src/themes"

	css, err := stylesheet(filepath.Join(root, "builtins"))
	if err != nil {
		log.Fatal(err)
	}

	if err = os.WriteFile(filepath.Join(root, "builtins.css"), []byte(css), 0644); err != nil {
		log.Fatal(err)
	}
}
