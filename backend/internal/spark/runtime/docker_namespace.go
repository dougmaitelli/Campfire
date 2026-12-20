package runtime

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

type idRange struct{ inside, outside, count uint64 }
type idMap []idRange

func parseIDMap(data []byte) (idMap, error) {
	var result idMap

	for line := range strings.Lines(strings.TrimSpace(string(data))) {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			return nil, errors.New("invalid Docker namespace ID map")
		}

		var values [3]uint64

		for i, s := range fields {
			n, err := strconv.ParseUint(s, 10, 32)
			if err != nil {
				return nil, err
			}

			values[i] = n
		}

		r := idRange{values[0], values[1], values[2]}
		if r.count == 0 || r.outside == 0 || r.outside+r.count > math.MaxUint32 || r.inside+r.count > math.MaxUint32 {
			return nil, errors.New("invalid rootless Docker ID range")
		}

		result = append(result, r)
	}

	return result, nil
}

func (m idMap) host(id uint64) (int, error) {
	for _, r := range m {
		if id >= r.inside && id-r.inside < r.count {
			return int(r.outside + id - r.inside), nil
		}
	}

	return 0, fmt.Errorf("container ID %d is outside Docker's namespace mapping", id)
}

type dockerNamespace struct {
	uid, gid   int
	uids, gids idMap
}

func (n *dockerNamespace) gameOwner(user string) (int, int, error) {
	u, g, both := strings.Cut(user, ":")
	if !both {
		g = u
	}

	uid, uerr := strconv.ParseUint(u, 10, 32)

	gid, gerr := strconv.ParseUint(g, 10, 32)
	if uerr != nil || gerr != nil || uid == 0 || uid == math.MaxUint32 || gid == math.MaxUint32 {
		return 0, 0, errors.New("invalid numeric game user")
	}

	if n == nil {
		return int(uid), int(gid), nil
	}

	hostUID, err := n.uids.host(uid)
	if err != nil {
		return 0, 0, err
	}

	hostGID, err := n.gids.host(gid)

	return hostUID, hostGID, err
}

func (m *Manager) assignFileOwner(file *os.File, user string) error {
	uid, gid, err := m.namespace.gameOwner(user)
	if err != nil {
		return err
	}

	if m.chown != nil {
		return m.chown(file, uid, gid)
	}

	return nil
}

// AllowDockerTraversal grants only the daemon account search access to a
// Spark-owned parent of a bind mount. Its private files retain their own modes.
func (m *Manager) AllowDockerTraversal(ctx context.Context, directory string) error {
	if m.namespace == nil {
		return nil
	}

	info, err := os.Stat(directory)
	if err != nil {
		return err
	}
	// With POSIX ACLs the group mode bits represent the current mask.
	mask := (info.Mode().Perm()>>3)&7 | 1

	acl := fmt.Sprintf("u:%d:--x,m::%o", m.namespace.uid, uint32(mask))
	if err := exec.CommandContext(ctx, "setfacl", "-m", acl, "--", directory).Run(); err != nil {
		return fmt.Errorf("grant rootless Docker traversal on %s (requires setfacl and filesystem ACLs): %w", directory, err)
	}

	return nil
}

// ConfigureDocker reads the local daemon's actual user namespace before
// accepting work. Only kernel-provided mappings are used for host chowns.
func (m *Manager) ConfigureDocker(ctx context.Context) error {
	if m.probeNamespace != nil {
		if err := m.probeNamespace(ctx); err != nil {
			return err
		}
	}

	return m.AllowDockerTraversal(ctx, m.Directory)
}
