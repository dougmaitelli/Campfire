package runtime

import (
	"io"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"campfire/internal/shared/model"
)

// Release packaging sets this to the digest emitted by the installer image build.
// An unpackaged Spark never silently falls back to a mutable tag.
var steamCMDImage string
var pinnedInstaller = regexp.MustCompile(`^[a-z0-9][a-z0-9./:_-]*@sha256:[0-9a-f]{64}$`)

// SupportsSteamCMD reports whether this Spark has a compatible pinned installer.
func (*Manager) SupportsSteamCMD() bool {
	return runtime.GOOS == "linux" && runtime.GOARCH == "amd64" && pinnedInstaller.MatchString(steamCMDImage)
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
