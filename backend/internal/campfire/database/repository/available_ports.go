package repository

import (
	"context"
	"net/netip"
	"slices"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/pagination"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

// AvailablePorts projects the same reservations used during admission into free
// ranges. Do not disclose the servers, jobs, or container ports behind a hole.
func (r *ServerRepository) AvailablePorts(ctx context.Context, spark model.Spark, excludeID string) ([]model.PortAllocation, error) {
	servers, err := reservedServers(r.db.WithContext(ctx), spark.ID, excludeID)
	if err != nil {
		return nil, err
	}

	return availablePorts(spark.PortAllocations, reservedPorts(servers)), nil
}

func availablePorts(allocations []model.PortAllocation, ports []model.ServerPort) []model.PortAllocation {
	free := []model.PortAllocation{}

	for _, allocation := range allocations {
		ip, _ := netip.ParseAddr(allocation.BindIP)

		var used []int

		for _, p := range ports {
			if p.Protocol == allocation.Protocol && p.HostPort >= allocation.Start && p.HostPort <= allocation.End {
				other, _ := netip.ParseAddr(p.BindIP)
				if bindAddressesOverlap(ip, other) {
					used = append(used, p.HostPort)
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

	return free
}

// ProvisioningScope distinguishes fleet visibility from permission to configure ports.
type ProvisioningScope struct {
	UserID, RoleID                int64
	Admin, IncludeConfiguredPorts bool
	SparkID                       string // Empty for the full wizard; otherwise constrain the same eligibility query.
}

// ProvisioningCatalog counts only eligible Sparks and reads IDs and names for this page.
func (r *SparkRepository) ProvisioningCatalog(ctx context.Context, scope ProvisioningScope, page pagination.Request) (pagination.Page[model.ProvisioningItem], error) {
	query := eligibleSparks(r.db.WithContext(ctx), scope.UserID, scope.RoleID, scope.Admin)
	return pagination.Read[model.ProvisioningItem](query.Select("id, name").Order("created_at, id"), page)
}

// ListProvisioning reads eligible destinations and their port reservations in one snapshot.
func (r *SparkRepository) ListProvisioning(ctx context.Context, scope ProvisioningScope) ([]model.Spark, error) {
	var sparks []model.Spark

	err := database.ReadSnapshot(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		eligible := eligibleSparks(tx, scope.UserID, scope.RoleID, scope.Admin).Session(&gorm.Session{})
		if scope.SparkID != "" {
			eligible = eligible.Where("sparks.id = ?", scope.SparkID).Session(&gorm.Session{})
		}

		var err error

		sparks, err = listSparks(eligible)
		if err != nil || len(sparks) == 0 {
			return err
		}

		rows, err := provisioningReservations(tx, eligible)
		if err != nil {
			return err
		}

		ports := make(map[string][]model.ServerPort)
		for _, row := range rows {
			ports[row.SparkID] = append(ports[row.SparkID], effectiveReservation(row).Ports...)
		}

		for i := range sparks {
			spark := &sparks[i]
			if scope.IncludeConfiguredPorts {
				spark.ConfiguredPortAllocations = spark.PortAllocations
			}

			spark.PortAllocations = availablePorts(spark.PortAllocations, ports[spark.ID])
		}

		return nil
	})

	return sparks, err
}
