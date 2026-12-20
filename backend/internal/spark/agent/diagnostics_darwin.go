//go:build !production

package agent

import (
	"encoding/binary"
	"runtime"

	"campfire/internal/shared/model"

	"golang.org/x/sys/unix"
)

func hostDiagnostics() *model.SparkDiagnostics {
	d := &model.SparkDiagnostics{LogicalCPUs: new(runtime.NumCPU())}
	if total, err := unix.SysctlUint64("hw.memsize"); err == nil {
		d.MemoryTotalBytes = &total
	}

	// Darwin's 64-bit struct loadavg contains three 32-bit averages,
	// followed by an aligned long giving their fixed-point scale.
	if data, err := unix.SysctlRaw("vm.loadavg"); err == nil && len(data) == 24 {
		if scale := binary.NativeEndian.Uint64(data[16:]); scale != 0 {
			d.Load1 = new(float64(binary.NativeEndian.Uint32(data)) / float64(scale))
		}
	}

	return d
}
