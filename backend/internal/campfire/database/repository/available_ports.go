package repository

import (
	"context"
	"net/netip"
	"slices"

	"campfire/internal/shared/model"
)

func bindAddressesOverlap(a, b netip.Addr) bool {
	return a == b || (a.BitLen() == b.BitLen() && (a.IsUnspecified() || b.IsUnspecified()))
}

// AvailablePorts projects the same reservations used during admission into free
// ranges. Do not disclose the servers, jobs, or container ports behind a hole.
func (r *ServerRepository) AvailablePorts(ctx context.Context, spark model.Spark, excludeID string) ([]model.PortAllocation, error) {
	servers, err := reservedServers(r.db.WithContext(ctx), spark.ID, excludeID)
	if err != nil {
		return nil, err
	}

	free := []model.PortAllocation{}

	for _, allocation := range spark.PortAllocations {
		ip, _ := netip.ParseAddr(allocation.BindIP)

		var used []int

		for _, server := range servers {
			for _, p := range effectiveReservation(server).Ports {
				if p.Protocol == allocation.Protocol && p.HostPort >= allocation.Start && p.HostPort <= allocation.End {
					other, _ := netip.ParseAddr(p.BindIP)
					if bindAddressesOverlap(ip, other) {
						used = append(used, p.HostPort)
					}
				}
			}
		}

		slices.Sort(used)

		end := allocation.End
		for _, port := range used {
			if allocation.Start < port {
				allocation.End = port - 1
				free = append(free, allocation)
			}

			allocation.Start = port + 1
		}

		if allocation.Start <= end {
			allocation.End = end
			free = append(free, allocation)
		}
	}

	return free, nil
}
