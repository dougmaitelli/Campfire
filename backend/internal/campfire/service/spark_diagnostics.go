package service

import (
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
	"context"
	"slices"
	"time"
)

// SparkProbe distinguishes unavailable measurements from a successful live sample.
type SparkProbe struct {
	Status        string                  `json:"status"`
	Protocol      int                     `json:"protocol"`
	Version       string                  `json:"version"`
	RoundTripMS   int64                   `json:"round_trip_ms,omitempty"`
	ClockOffsetMS int64                   `json:"clock_offset_ms,omitempty"`
	Live          *model.SparkDiagnostics `json:"live,omitempty"`
}

// SparkLogs follows retained and new agent records from the connected Spark.
func (s *SparkService) SparkLogs(ctx context.Context, id string, emit func(model.ConsoleEvent) error) error {
	source, ok := s.connectivity.(interface {
		SparkLogs(context.Context, string, func(model.ConsoleEvent) error) error
	})
	if !ok {
		return ErrDeploymentUnavailable
	}

	return source.SparkLogs(ctx, id, emit)
}

// Diagnostics reports a host sample from the current connection if supported.
func (s *SparkService) Diagnostics(ctx context.Context, id string) (SparkProbe, error) {
	spark, err := s.Get(ctx, id)
	if err != nil {
		return SparkProbe{}, err
	}

	report := SparkProbe{Status: "offline", Protocol: spark.Protocol, Version: spark.AgentVersion}
	if spark.Disabled {
		report.Status = "disabled"
		return report, nil
	}

	if !spark.Connected {
		return report, nil
	}

	probe, ok := s.connectivity.(interface {
		ReadDiagnostics(context.Context, string) (*model.SparkDiagnostics, error)
	})
	if !ok || !slices.Contains(spark.Capabilities, protocol.CapabilityDiagnostics) {
		report.Status = "unsupported"
		return report, nil
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	start := time.Now()

	live, err := probe.ReadDiagnostics(ctx, id)
	if err != nil || live == nil {
		report.Status = "unavailable"
		return report, nil
	}

	elapsed := time.Since(start)
	report.Live = live
	report.Status = "connected"
	report.RoundTripMS = elapsed.Milliseconds()
	report.ClockOffsetMS = live.ClockMS - start.Add(elapsed/2).UnixMilli()

	return report, nil
}
