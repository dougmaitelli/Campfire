package service

import (
	"math"
	"net/netip"
	"strings"

	"campfire/internal/campfire/gameaddress"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
	"campfire/internal/shared/validation"
)

func validateSettings(settings *model.SparkSettings) error {
	address := strings.TrimSpace(settings.GameAddress)
	if address != "" {
		if ip, err := netip.ParseAddr(address); err == nil && ip.Zone() == "" {
			address = ip.Unmap().String()
		} else if !utils.IsValidHostname(address) {
			return validation.Detail(ErrInvalidSettings, "spark.config.game_address")
		} else {
			address = strings.ToLower(address)
		}
	}

	if address != "" && !gameaddress.UsableDefaultHost(address) {
		return validation.Detail(ErrInvalidSettings, "spark.config.public_host")
	}

	settings.GameAddress = address

	if math.IsNaN(settings.CPULimit) || math.IsInf(settings.CPULimit, 0) || settings.CPULimit < 0 || settings.CPULimit > limits.MaxCPU ||
		settings.MemoryMB < 0 || settings.MemoryMB > 9007199254740991 || settings.DiskMB < 0 || settings.DiskMB > 9007199254740991 {
		return validation.Detail(ErrInvalidSettings, "spark.config.resources")
	}

	if settings.PortAllocations == nil {
		settings.PortAllocations = make([]model.PortAllocation, 0)
	}

	if len(settings.PortAllocations) > limits.MaxSparkPortRanges {
		return validation.Detail(ErrInvalidSettings, "spark.config.range_limit")
	}

	for i := range settings.PortAllocations {
		allocation := &settings.PortAllocations[i]

		ip, err := netip.ParseAddr(strings.TrimSpace(allocation.BindIP))
		if err != nil || ip.Zone() != "" || ip.IsMulticast() {
			return validation.Detail(ErrInvalidSettings, "spark.config.bind_address")
		}

		ip = ip.Unmap()

		allocation.BindIP = ip.String()
		if allocation.Start < limits.MinPort || allocation.End > limits.MaxPort || allocation.End < allocation.Start ||
			(allocation.Protocol != model.NetworkTCP && allocation.Protocol != model.NetworkUDP) {
			return validation.Detail(ErrInvalidSettings, "spark.config.port_range")
		}

		for _, previous := range settings.PortAllocations[:i] {
			previousIP, _ := netip.ParseAddr(previous.BindIP)

			sameBind := previousIP == ip || (previousIP.BitLen() == ip.BitLen() && (previousIP.IsUnspecified() || ip.IsUnspecified()))
			if sameBind && previous.Protocol == allocation.Protocol && previous.Start <= allocation.End && allocation.Start <= previous.End {
				return validation.Detail(ErrInvalidSettings, "spark.config.overlapping_ports")
			}
		}
	}

	return nil
}
func validateChanges(input *model.SparkChanges) error {
	settings := model.SparkSettings{}
	if input.GameAddress != nil {
		settings.GameAddress = *input.GameAddress
	}

	if input.CPULimit != nil {
		settings.CPULimit = *input.CPULimit
	}

	if input.MemoryMB != nil {
		settings.MemoryMB = *input.MemoryMB
	}

	if input.DiskMB != nil {
		settings.DiskMB = *input.DiskMB
	}

	if input.PortAllocations != nil {
		settings.PortAllocations = append([]model.PortAllocation{}, (*input.PortAllocations)...)
	}

	if err := validateSettings(&settings); err != nil {
		return err
	}

	if input.GameAddress != nil {
		input.GameAddress = &settings.GameAddress
	}

	if input.PortAllocations != nil {
		input.PortAllocations = &settings.PortAllocations
	}

	return nil
}
