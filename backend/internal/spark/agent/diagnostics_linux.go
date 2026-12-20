package agent

import (
	"bufio"
	"os"
	"strconv"
	"strings"

	"campfire/internal/shared/model"

	"golang.org/x/sys/unix"
)

// hostLogicalCPUs uses the same host scope as the load average, rather than
// the CPU quota or affinity of the Spark process.
func hostLogicalCPUs() *int {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	s := bufio.NewScanner(f)
	n := 0

	for s.Scan() {
		identifier, _, _ := strings.Cut(s.Text(), " ")

		suffix, ok := strings.CutPrefix(identifier, "cpu")
		if !ok {
			break
		}

		if _, err := strconv.ParseUint(suffix, 10, 32); err == nil {
			n++
		}
	}

	if s.Err() != nil || n == 0 {
		return nil
	}

	return &n
}

func hostDiagnostics() *model.SparkDiagnostics {
	d := &model.SparkDiagnostics{LogicalCPUs: hostLogicalCPUs()}

	var sys unix.Sysinfo_t
	if unix.Sysinfo(&sys) == nil {
		d.Load1 = new(float64(sys.Loads[0]) / 65536)
		d.MemoryTotalBytes = new(sys.Totalram * uint64(sys.Unit))
		d.MemoryFreeBytes = new(sys.Freeram * uint64(sys.Unit))
	}

	return d
}
