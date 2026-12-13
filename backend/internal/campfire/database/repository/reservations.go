package repository

import (
	"errors"
	"net/netip"

	"campfire/internal/campfire/database"
	"campfire/internal/shared/model"
	"campfire/internal/shared/validation"

	"gorm.io/gorm"
)

func reservedServers(tx *gorm.DB, sparkID, excludeID string) ([]database.Server, error) {
	return reservationRows(tx, sparkID, excludeID, 0, true)
}

// A provisioning grant exposes free ports, not the servers holding them. Include
// both sides of unfinished transfers even when the caller cannot view the server.
func provisioningReservations(tx, eligible *gorm.DB) ([]database.Server, error) {
	nodes := eligible.Select("1").Where("sparks.id IN (servers.spark_id, moving.source_spark_id, moving.target_spark_id)")
	return reservedServers(tx.Where("EXISTS (?)", nodes), "", "")
}

// Project both sides of a transfer from one database snapshot. The server row
// supplies the current placement; the job supplies only the opposite hold.
func reservationRows(tx *gorm.DB, sparkID, excludeID string, userID int64, admin bool) ([]database.Server, error) {
	jobs := unfinishedJobs(tx.Session(&gorm.Session{NewDB: true})).Select("source_server_id, source_spark_id, target_spark_id, data").Where("type = ?", model.JobTransfer)

	query := tx.Table("servers").Joins("LEFT JOIN (?) AS moving ON moving.source_server_id = servers.id", jobs).
		Select("servers.id, servers.spark_id, servers.cpu_limit, servers.memory_mb, servers.disk_mb, servers.ports, servers.retained_reservation, moving.source_spark_id AS source_node, moving.target_spark_id AS target_node, moving.data AS transfer_data")
	if sparkID != "" {
		query = query.Where("(servers.spark_id = ? OR moving.source_spark_id = ? OR moving.target_spark_id = ?)", sparkID, sparkID, sparkID)
	}

	if excludeID != "" {
		query = query.Where("servers.id <> ?", excludeID)
	}

	var rows []struct {
		database.Server        `gorm:"embedded"`
		SourceNode, TargetNode string
		TransferData           *string
	}
	if err := authorizedServers(query, userID, admin).Scan(&rows).Error; err != nil {
		return nil, err
	}

	servers := make([]database.Server, 0, len(rows))
	for _, row := range rows {
		if sparkID == "" || sparkID == row.SparkID {
			servers = append(servers, row.Server)
		}

		if row.TransferData == nil {
			continue
		}

		other := row.TargetNode
		if row.SparkID == row.TargetNode {
			other = row.SourceNode
		}

		if sparkID != "" && sparkID != other {
			continue
		}

		job := database.ServerJob{Type: model.JobTransfer, Data: *row.TransferData}

		data, err := job.TransferData()
		if err != nil {
			return nil, err
		}

		hold := row.Server
		hold.SparkID = other
		hold.RetainedReservation = nil

		hold.Ports = data.TargetPorts
		if other == row.SourceNode {
			hold.Ports = data.SourcePorts
			hold.DiskMB = max(hold.DiskMB, data.SourceDiskMB)
		}

		servers = append(servers, hold)
	}

	return servers, nil
}

func effectiveReservation(server database.Server) model.ResourceReservation {
	r := (model.ServerConfiguration{CPULimit: server.CPULimit, MemoryMB: server.MemoryMB, DiskMB: server.DiskMB, Ports: server.Ports}).Reservation()
	if server.RetainedReservation != nil {
		r = r.Union(server.RetainedReservation.ResourceReservation)
	}

	return r
}

func bindAddressesOverlap(a, b netip.Addr) bool {
	return a == b || (a.BitLen() == b.BitLen() && (a.IsUnspecified() || b.IsUnspecified()))
}

func reservedPorts(servers []database.Server) []model.ServerPort {
	capacity := 0
	for i := range servers {
		capacity += len(servers[i].Ports)
		if retained := servers[i].RetainedReservation; retained != nil {
			capacity += len(retained.Ports)
		}
	}

	if capacity == 0 {
		return nil
	}

	ports := make([]model.ServerPort, 0, capacity)
	for _, server := range servers {
		ports = append(ports, effectiveReservation(server).Ports...)
	}

	return ports
}

func bindingInUse(candidate model.ServerPort, reserved []model.ServerPort) bool {
	ip, _ := netip.ParseAddr(candidate.BindIP)
	for _, port := range reserved {
		if port.HostPort != candidate.HostPort || port.Protocol != candidate.Protocol {
			continue
		}

		other, _ := netip.ParseAddr(port.BindIP)
		if bindAddressesOverlap(ip, other) {
			return true
		}
	}

	return false
}

func checkReservations(spark database.Spark, servers []database.Server) error {
	var (
		conflicts []error
		cpu       float64
	)

	var memory, disk int64

	var ports []model.ServerPort

	for _, server := range servers {
		r := effectiveReservation(server)
		cpu += r.CPULimit
		memory += r.MemoryMB
		disk += r.DiskMB
		// Old and new bindings may overlap on the same server, but its
		// desired bindings must coexist within a single container.
		for i, port := range server.Ports {
			if bindingInUse(port, server.Ports[:i]) {
				conflicts = append(conflicts, validation.Failure(ErrServerConflict, "server.reservation.port_in_use", port.HostPort, port.Protocol, port.BindIP))
			}
		}

		for _, port := range r.Ports {
			allowed := false

			for _, allocation := range spark.PortAllocations {
				if allocation.BindIP == port.BindIP && allocation.Protocol == port.Protocol && allocation.Start <= port.HostPort && port.HostPort <= allocation.End {
					allowed = true
					break
				}
			}

			if !allowed {
				return ErrServerPlacement
			}

			if bindingInUse(port, ports) {
				conflicts = append(conflicts, validation.Failure(ErrServerConflict, "server.reservation.port_in_use", port.HostPort, port.Protocol, port.BindIP))
			}
		}

		ports = append(ports, r.Ports...)
	}

	if spark.CPULimit > 0 && cpu > spark.CPULimit+1e-9 {
		conflicts = append(conflicts, validation.Failure(ErrServerConflict, "server.reservation.cpu_capacity"))
	}

	if spark.MemoryMB > 0 && memory > spark.MemoryMB {
		conflicts = append(conflicts, validation.Failure(ErrServerConflict, "server.reservation.memory_capacity"))
	}

	if spark.DiskMB > 0 && disk > spark.DiskMB {
		conflicts = append(conflicts, validation.Failure(ErrServerConflict, "server.reservation.disk_capacity"))
	}

	return errors.Join(conflicts...)
}
