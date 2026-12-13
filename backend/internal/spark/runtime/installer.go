package runtime

import (
	"runtime"

	"campfire/internal/shared/model"
)

var steamCMDImage = "ghcr.io/dougmaitelli/campfire-images/steamcmd:latest"

// SupportsSteamCMD reports whether the managed installer supports this platform.
func (m *Manager) SupportsSteamCMD() bool {
	return m.containers().SupportsSteamCMD()
}

func (dockerHost) SupportsSteamCMD() bool {
	return runtime.GOOS == "linux" && runtime.GOARCH == "amd64" && steamCMDImage != ""
}

func installerImage(i *model.Installer) string {
	if i.IsSteamCMD() {
		return steamCMDImage
	}

	return i.Image
}
