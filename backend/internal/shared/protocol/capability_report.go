package protocol

import (
	"slices"
	"strconv"
	"strings"

	"campfire/internal/shared/model"
)

// CapabilityReport describes the panel's catalog in protocol order. Only exact,
// negotiated IDs are available. Other offers are informational, not compatible.
func CapabilityReport(connected bool, negotiated, advertised []string) []model.SparkCapability {
	catalog := SupportedCapabilities()

	report := make([]model.SparkCapability, 0, len(catalog))
	for _, id := range catalog {
		prefix := id[:strings.LastIndex(id, ".v")+2]
		version, _ := strconv.Atoi(id[len(prefix):])

		row := model.SparkCapability{ID: id, LatestVersion: version, State: "unknown"}
		switch {
		case !connected:
		case slices.Contains(negotiated, id):
			row.State, row.SupportedVersion, row.LatestVersion = "available", version, 0
		default:
			row.State = "unavailable"

			for _, offer := range advertised {
				raw, ok := strings.CutPrefix(offer, prefix)
				if !ok {
					continue
				}

				v, err := strconv.Atoi(raw)
				if err == nil && strconv.Itoa(v) == raw && v > row.SupportedVersion && v < version {
					row.State, row.SupportedVersion = "outdated", v
				}
			}
		}

		report = append(report, row)
	}

	return report
}
