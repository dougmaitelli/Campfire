package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func (m *Manager) initLocalHost(ctx context.Context) {
	m.setInitialQuota(detectDiskQuota(ctx, m.Directory))
	m.probeNamespace = m.inspectDockerNamespace
}

// CheckDocker validates the runtime before enrollment. Probe ACL support on the
// actual filesystems without changing permissions on a running Spark.
func CheckDocker(ctx context.Context, dataDir string) (string, error) {
	socket, err := dockerSocket()
	if err != nil {
		return "", err
	}

	m := Manager{Docker: Docker{}}
	if err := m.inspectDockerNamespace(ctx); err != nil {
		return "", err
	}

	if m.namespace == nil {
		return "rootful unix://" + socket, nil
	}

	for _, parent := range []string{dataDir, filepath.Join(dataDir, "runtime"), filepath.Join(dataDir, "game-integrations")} {
		probe, err := os.MkdirTemp(parent, ".docker-acl-")
		if errors.Is(err, os.ErrNotExist) && parent != dataDir {
			continue
		}

		if err != nil {
			return "", err
		}

		if err := errors.Join(m.AllowDockerTraversal(ctx, probe), os.Remove(probe)); err != nil {
			return "", err
		}
	}

	return "rootless unix://" + socket, nil
}

func (m *Manager) inspectDockerNamespace(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	output, err := m.Docker.Run(ctx, nil, "info", "--format", "{{json .}}")
	if err != nil {
		return fmt.Errorf("inspect Docker daemon at configured local socket: %w", err)
	}

	var info struct {
		SecurityOptions                                []string
		CgroupVersion, CgroupDriver                    string
		MemoryLimit, SwapLimit, CPUCfsQuota, PidsLimit bool
	}
	if err := json.Unmarshal([]byte(output), &info); err != nil {
		return fmt.Errorf("read Docker daemon information: %w", err)
	}

	hasOption := func(name string) bool {
		for _, option := range info.SecurityOptions {
			key, _, _ := strings.Cut(option, ",")
			if key == "name="+name {
				return true
			}
		}

		return false
	}
	if !hasOption("rootless") {
		if hasOption("userns") {
			return errors.New("rootful Docker with userns-remap is unsupported")
		}

		return nil
	}

	if info.CgroupVersion != "2" || info.CgroupDriver != "systemd" || !info.MemoryLimit || !info.SwapLimit || !info.CPUCfsQuota || !info.PidsLimit {
		return errors.New("rootless Docker requires cgroup v2 with systemd and delegated CPU, memory, swap and PID limits")
	}

	socket, err := dockerSocket()
	if err != nil {
		return err
	}

	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return err
	}

	defer func() { _ = conn.Close() }()

	local, ok := conn.(*net.UnixConn)
	if !ok {
		return errors.New("expected a local Unix connection to Docker")
	}

	raw, err := local.SyscallConn()
	if err != nil {
		return err
	}

	var (
		peer    *unix.Ucred
		peerErr error
	)

	if err := raw.Control(func(fd uintptr) { peer, peerErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }); err != nil {
		return err
	}

	if peerErr != nil {
		return peerErr
	}

	proc, err := os.OpenRoot(fmt.Sprintf("/proc/%d", peer.Pid))
	if err != nil {
		return err
	}

	defer func() { _ = proc.Close() }()

	readMap := func(name string, owner uint32) (idMap, error) {
		data, err := proc.ReadFile(name)
		if err != nil {
			return nil, err
		}

		ids, err := parseIDMap(data)
		if err != nil {
			return nil, err
		}

		root, err := ids.host(0)
		if err != nil || root != int(owner) {
			return nil, fmt.Errorf("rootless Docker requires the daemon's direct Unix socket (%s)", name)
		}

		return ids, nil
	}

	n := &dockerNamespace{uid: int(peer.Uid), gid: int(peer.Gid)}
	if n.uids, err = readMap("uid_map", peer.Uid); err != nil {
		return err
	}

	if n.gids, err = readMap("gid_map", peer.Gid); err != nil {
		return err
	}

	m.namespace = n

	return nil
}
