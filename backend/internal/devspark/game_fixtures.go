//go:build !production

package devspark

import (
	"archive/zip"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"campfire/internal/devfixture"
	"campfire/internal/shared/model"
)

// The readable IDs predate the development inventory's generated Ember IDs.
func minecraftFixture(id string) bool {
	switch id {
	case devfixture.MinecraftEmberID, devfixture.CurrentMinecraftEmberID, "mock-minecraft", "mock-current", restartExampleEmberID, syncExampleEmberID:
		return true
	}

	return false
}

func mockDeploymentFiles(d model.Deployment) map[string]string {
	if d.Ember.Installer.IsSteamCMD() {
		if d.Ember.Installer.AppID == 896660 {
			return map[string]string{".config/unity3d/IronGate/Valheim/worlds_local/Campfire.db": "Simulated Valheim world"}
		}

		return map[string]string{}
	}

	if minecraftFixture(d.Configuration.EmberID) {
		files := devfixture.Files()
		files["logs/latest.log"] = ""

		return files
	}

	return nil
}

func timestampLog(content string) string {
	prefix := time.Now().UTC().Format(time.RFC3339Nano) + " "
	return prefix + strings.ReplaceAll(strings.TrimSuffix(content, "\n"), "\n", "\n"+prefix) + "\n"
}

const sampleArchiveName = "sample-server-pack.zip"

var sampleArchive = sync.OnceValue(func() string {
	var buf strings.Builder

	z := zip.NewWriter(&buf)

	files := devfixture.Files()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if !strings.HasPrefix(name, "config/") && !strings.HasPrefix(name, "world/") {
			continue
		}

		entry, err := z.Create(name)
		if err != nil {
			panic(err)
		}

		if content := files[name]; content != "" {
			if _, err := entry.Write([]byte(content)); err != nil {
				panic(err)
			}
		}
	}

	if err := z.Close(); err != nil {
		panic(err)
	}

	return buf.String()
})

func mockFiles() map[string]string {
	files := devfixture.Files()
	files[sampleArchiveName] = sampleArchive()

	return files
}
