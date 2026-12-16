package model

import "slices"

// ResourceReservation contains only placement resources, never server variables
// or other configuration. Ports are host bindings, not container destinations.
type ResourceReservation struct {
	CPULimit float64      `json:"cpu_limit"`
	MemoryMB int64        `json:"memory_mb"`
	DiskMB   int64        `json:"disk_mb"`
	Ports    []ServerPort `json:"ports,omitempty"`
}

// ReservationSnapshot is internal accounting for an observed container (and
// its volume). An empty revision means the snapshot is conservative.
type ReservationSnapshot struct {
	ResourceReservation
	Revision string `json:"revision,omitempty"`
	// A new allocation must reach Spark before it can reuse its local settings.
	// The old container or volume may still need a reservation after delivery.
	AllocationSynced bool `json:"allocation_synced,omitempty"`
}

// Reservation returns the configured resource limits and host port bindings.
func (c ServerConfiguration) Reservation() ResourceReservation {
	r := ResourceReservation{CPULimit: c.CPULimit, MemoryMB: c.MemoryMB, DiskMB: c.DiskMB}
	for _, p := range c.Ports {
		p.ContainerPort = 0
		r.Ports = append(r.Ports, p)
	}

	return r
}

// Union takes scalar maxima, not sums: these are limits for the same server.
func (r ResourceReservation) Union(other ResourceReservation) ResourceReservation {
	r.CPULimit = max(r.CPULimit, other.CPULimit)
	r.MemoryMB = max(r.MemoryMB, other.MemoryMB)
	r.DiskMB = max(r.DiskMB, other.DiskMB)

	r.Ports = slices.Clone(r.Ports)
	for _, p := range other.Ports {
		if !slices.Contains(r.Ports, p) {
			r.Ports = append(r.Ports, p)
		}
	}

	return r
}

// Equal compares resource limits and host bindings without regard to binding order.
func (r ResourceReservation) Equal(other ResourceReservation) bool {
	if r.CPULimit != other.CPULimit || r.MemoryMB != other.MemoryMB || r.DiskMB != other.DiskMB || len(r.Ports) != len(other.Ports) {
		return false
	}

	for _, p := range r.Ports {
		if !slices.Contains(other.Ports, p) {
			return false
		}
	}

	return true
}
