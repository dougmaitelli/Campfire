package repository

import (
	"errors"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/shared/model"
)

func TestRetainedWildcardBinding(t *testing.T) {
	const port = 2456

	binding := func(ip string, protocol model.NetworkProtocol) model.ServerPort {
		return model.ServerPort{BindIP: ip, HostPort: port, ContainerPort: port, Protocol: protocol}
	}
	old := binding("0.0.0.0", model.NetworkTCP)
	next := binding("127.0.0.1", model.NetworkTCP)
	other := binding("127.0.0.2", model.NetworkTCP)
	udp := binding("127.0.0.2", model.NetworkUDP)

	var spark database.Spark
	for _, p := range []model.ServerPort{old, next, other, udp} {
		spark.PortAllocations = append(spark.PortAllocations, model.PortAllocation{BindIP: p.BindIP, Protocol: p.Protocol, Start: port, End: port})
	}

	server := database.Server{Ports: []model.ServerPort{next}, RetainedReservation: &model.ReservationSnapshot{ResourceReservation: (model.ServerConfiguration{Ports: []model.ServerPort{old}}).Reservation()}}

	check := func(otherPort model.ServerPort) error {
		return checkReservations(spark, []database.Server{server, {Ports: []model.ServerPort{otherPort}}})
	}
	if err := check(udp); err != nil {
		t.Fatal("same server transition or unrelated protocol conflicts", err)
	}

	if err := check(other); !errors.Is(err, ErrServerConflict) {
		t.Fatal("wildcard no longer protected", err)
	}

	server.RetainedReservation = nil

	if err := check(other); err != nil {
		t.Fatal("released wildcard still conflicts", err)
	}

	server.Ports = append(server.Ports, old)

	if err := check(udp); !errors.Is(err, ErrServerConflict) {
		t.Fatal("overlapping bindings in one desired configuration must still conflict", err)
	}
}
