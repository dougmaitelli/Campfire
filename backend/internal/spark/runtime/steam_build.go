package runtime

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"campfire/internal/shared/utils"
)

// Steam prints quoted Valve KeyValues (with a log preamble for app_info_print).
// Follow a specific object path: beta builds and TargetBuildID are not the installed/public build.
func steamValue(text, root string, path ...string) string {
	text = utils.NormalizeCRLF(text)
	marker := `"` + root + `"`

	for {
		line, rest, ok := strings.Cut(text, "\n")
		if !ok {
			return ""
		}

		text = rest

		if strings.TrimSpace(line) == marker {
			break
		}
	}

	token := func() (string, bool) {
		text = strings.TrimLeft(text, " \t\r\n")
		if len(text) == 0 {
			return "", false
		}

		if text[0] == '{' || text[0] == '}' {
			v := text[:1]
			text = text[1:]

			return v, true
		}

		if text[0] != '"' {
			return "", false
		}

		for i := 1; i < len(text); i++ {
			if text[i] == '\\' {
				i++
				continue
			}

			if text[i] == '"' {
				v := text[:i+1]
				text = text[i+1:]

				return v, true
			}
		}

		return "", false
	}
	if first, _ := token(); first != "{" {
		return ""
	}

	var stack []string

	for {
		key, ok := token()
		if !ok {
			return ""
		}

		if key == "}" {
			if len(stack) == 0 {
				return ""
			}

			stack = stack[:len(stack)-1]

			continue
		}

		if key == "{" {
			return ""
		}

		value, ok := token()
		if !ok || value == "}" {
			return ""
		}

		key = key[1 : len(key)-1]
		if value == "{" {
			if len(stack) >= 64 {
				return ""
			}

			stack = append(stack, key)

			continue
		}

		if len(stack)+1 != len(path) || path[len(stack)] != key {
			continue
		}

		match := true

		for i, k := range stack {
			if path[i] != k {
				match = false
				break
			}
		}

		if match {
			return value[1 : len(value)-1]
		}
	}
}

func buildNumber(value string) uint64 {
	n, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0
	}

	return n
}

func (m *Manager) installedSteamBuild(id string, app uint32) uint64 {
	volume, err := m.volume(id)
	if err != nil {
		return 0
	}

	root, err := os.OpenRoot(volume)
	if err != nil {
		return 0
	}
	defer func() { _ = root.Close() }()

	appID := strconv.FormatUint(uint64(app), 10)

	f, err := root.OpenFile("steamapps/appmanifest_"+appID+".acf", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0
	}
	defer func() { _ = f.Close() }()

	const limit = 1 << 20

	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return 0
	}

	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit {
		return 0
	}

	manifest := string(data)
	if steamValue(manifest, "AppState", "appid") != appID {
		return 0
	}

	return buildNumber(steamValue(manifest, "AppState", "buildid"))
}

// Unlike a console tail, command metadata must retain its root object.
type commandMetadata struct{ data bytes.Buffer }

func (b *commandMetadata) Write(p []byte) (int, error) {
	if len(p) > 8<<20-b.data.Len() {
		return 0, errors.New("command metadata too large")
	}

	return b.data.Write(p)
}

func (m *Manager) publicSteamBuild(ctx context.Context, app uint32) (uint64, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	return m.containers().PublicSteamBuild(ctx, app)
}

func (h dockerHost) PublicSteamBuild(ctx context.Context, app uint32) (uint64, error) {
	name := "campfire-steam-check-" + rand.Text()
	id := strconv.FormatUint(uint64(app), 10)
	// No game mount, credentials or app_update. The inner timeout also bounds a
	// container left behind if the Spark process dies before its CLI returns.
	args := []string{"run", "--rm", "--name", name, "--memory", "512m", "--cpus", "0.5", "--pids-limit", "96", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--entrypoint", "/usr/bin/timeout", steamCMDImage, "-k", "5", "110", "/opt/steamcmd/steamcmd.sh", "+login", "anonymous", "+app_info_update", "1", "+app_info_print", id, "+quit"}

	var (
		text string
		err  error
	)

	if d, ok := h.Executor.(interface {
		runTo(context.Context, io.Reader, io.Writer, ...string) error
	}); ok {
		var out commandMetadata

		err = d.runTo(ctx, nil, &out, args...)
		text = out.data.String()
	} else {
		text, err = h.Run(ctx, nil, args...)
	}

	if ctx.Err() != nil {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()

		_ = h.RemoveContainer(cleanup, name, true)
	}

	if err != nil {
		return 0, err
	}

	build := buildNumber(steamValue(text, id, "depots", "branches", "public", "buildid"))
	if build == 0 {
		return 0, fmt.Errorf("no public build ID for Steam app %d", app)
	}

	return build, nil
}
