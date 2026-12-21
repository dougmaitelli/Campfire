package runtime

import (
	"encoding/binary"
	"unicode/utf8"

	"campfire/internal/campfire/plugins"
)

const (
	memoryPages      = (32 << 20) / 65536
	tableEntries     = 4096
	sectionEntries   = 4096
	maxFunctionIndex = 2*sectionEntries - 1 // Imported functions precede module-defined functions.
)

// Wazero's page limit applies only to linear memory. Its binary decoder can
// allocate from vector lengths before verifying the section includes that many
// bytes. Bound these separately, before handing even a preview to wazero.
// Wazero remains responsible for validating the instructions and module.
type wasmReader []byte

func (r *wasmReader) take(n uint32) wasmReader {
	if n > uint32(len(*r)) {
		*r = nil
		return nil
	}

	v := (*r)[:n]
	*r = (*r)[n:]

	return v
}

func (r *wasmReader) octet() byte {
	if b := r.take(1); b != nil {
		return b[0]
	}

	return 0xff
}

// A nil reader denotes a malformed or over-budget field, not EOF.
func (r *wasmReader) count(limit uint32) uint32 {
	v, n := binary.Uvarint(*r)
	if n <= 0 || n > 5 || v > uint64(limit) {
		*r = nil
		return 0
	}

	*r = (*r)[n:]

	return uint32(v)
}

func (r *wasmReader) vector(limit uint32) wasmReader {
	return r.take(r.count(limit))
}

// Strip custom sections, including debug names with their own nested vectors.
// Most toolchains emit these last, so the executable is usually just a subslice.
func boundedModule(wasm []byte) []byte {
	if len(wasm) < 8 || len(wasm) > plugins.MaxPackageBytes {
		return nil
	}

	module := wasm[:8:8]

	var seen uint16

	r := wasmReader(wasm[8:])
	for sections := 0; len(r) != 0; sections++ {
		start := r
		id := r.octet()

		section := r.vector(plugins.MaxPackageBytes)
		if sections >= 128 || section == nil {
			return nil
		}

		if id == 0 {
			if name := section.vector(1024); name == nil || !utf8.Valid(name) {
				return nil
			}

			continue
		}

		if id > 12 || seen&(1<<id) != 0 || !boundedSection(id, section) {
			return nil
		}

		seen |= 1 << id

		if len(module) == len(wasm)-len(start) {
			end := len(wasm) - len(r)
			module = wasm[:end:end]
		} else {
			module = append(module, start[:len(start)-len(r)]...)
		}
	}

	return module
}

func boundedSection(id byte, r wasmReader) bool {
	count := r.count(sectionEntries)

	switch id {
	case 1: // Numeric function signatures, at most one result per call.
		for range count {
			if r.octet() != 0x60 || !numericTypes(r.vector(32)) || !numericTypes(r.vector(1)) {
				return false
			}
		}
	case 2: // Only function imports. Linking checks the exact names and signatures.
		for range count {
			if string(r.vector(8)) != "campfire" || r.vector(128) == nil || r.octet() != 0 {
				return false
			}

			r.count(sectionEntries - 1)
		}
	case 3, 6: // Function indices and globals have no nested vectors.
		return r != nil && len(r) <= 64<<10
	case 4: // One funcref table, always with an explicit maximum.
		if count != 1 || r.octet() != 0x70 || r.octet() != 1 {
			return false
		}

		r.count(tableEntries)
		r.count(tableEntries)
	case 5: // A missing maximum is enforced by WithMemoryLimitPages.
		flags := r.octet()
		if count != 1 || flags > 1 {
			return false
		}

		r.count(memoryPages)

		if flags == 1 {
			r.count(memoryPages)
		}
	case 7: // Exports.
		if count > 64 {
			return false
		}

		for range count {
			r.vector(128)
			r.octet()
			r.count(maxFunctionIndex)
		}
	case 9, 11: // Active element/data segments with i32.const offsets.
		remaining := uint32(tableEntries)

		for range count {
			flags := r.count(2)
			if flags == 2 {
				r.count(0) // Explicit table or memory index must be zero.
			} else if flags != 0 {
				return false
			}

			if r.octet() != 0x41 {
				return false
			}

			r.count(32 << 20)

			if r.octet() != 0x0b {
				return false
			}

			if id == 11 {
				r.vector(plugins.MaxPackageBytes)
			} else {
				if flags == 2 && r.octet() != 0 { // elemkind: funcref
					return false
				}

				n := r.count(remaining)

				remaining -= n
				for range n {
					r.count(maxFunctionIndex)
				}
			}
		}
	case 10: // A tiny encoded function can expand into billions of locals.
		if len(r) > 256<<10 {
			return false
		}

		remaining := uint32(16 << 10)

		for range count {
			body := r.vector(16 << 10)

			locals := uint32(1024)
			for range body.count(locals) {
				n := body.count(min(remaining, locals))
				remaining -= n
				locals -= n

				if !numericTypes(body.take(1)) {
					return false
				}
			}

			if len(body) == 0 {
				return false
			}
		}
	case 12: // Data count only.
	default: // In particular no start section: only handle may run guest code.
		return false
	}

	return r != nil && len(r) == 0
}

func numericTypes(types wasmReader) bool {
	for _, t := range types {
		if t < 0x7c || t > 0x7f {
			return false
		}
	}

	return types != nil
}
