package runtime

import (
	"io"
	"runtime"
	"strconv"
	"strings"

	"campfire/internal/shared/model"
)

var steamCMDImage = "ghcr.io/dougmaitelli/campfire-images/steamcmd:latest"

// SupportsSteamCMD reports whether the managed installer supports this platform.
func (*Manager) SupportsSteamCMD() bool {
	return runtime.GOOS == "linux" && runtime.GOARCH == "amd64" && steamCMDImage != ""
}

func installerImage(i *model.Installer) string {
	if i.IsSteamCMD() {
		return steamCMDImage
	}

	return i.Image
}

// Both installer types use the same container custody, limits, logs and cleanup.
// Never expose game variables as environment or executable text to SteamCMD.
func installerCommand(d model.Deployment, args []string) ([]string, io.Reader) {
	i := d.Ember.Installer
	if i.IsSteamCMD() {
		args = append(args, steamCMDImage, strconv.FormatUint(uint64(i.AppID), 10))
		if i.Platform == "windows" {
			args = append(args, "windows")
		}

		return args, nil
	}

	args = append(args, "--entrypoint", i.Entrypoint, "-i", "--cap-add", "SETUID", "--cap-add", "SETGID", "--cap-add", "SYS_CHROOT")
	args = append(args, environmentArgs(environment(d))...)

	return append(args, i.Image, "-e", "-s"), strings.NewReader(strings.ReplaceAll(i.Script, "\r\n", "\n"))
}
