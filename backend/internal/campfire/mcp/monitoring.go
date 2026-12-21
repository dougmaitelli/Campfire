package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func (p *panelAPI) registerMonitoring(s *sdk.Server, opts toolOptions) {
	addTool(s, "get_server_metrics", "Read the latest stored measurements for one server, not a live poll. Check sample timestamps, ages and error indicators; null means unavailable, not zero. CPU percent uses one logical CPU as 100%.", true, p.serverMetrics)
	addTool(s, "get_server_metric_history", "Get completed CPU and memory buckets for one server and a bounded time window. The returned from/to are the panel's aligned half-open interval. Missing values are null; disk is only available in latest metrics.", true, p.serverMetricHistory)
	addTool(s, "get_server_availability_history", "Read observed online/offline coverage for the last 24 hours in five-minute buckets. Seconds not covered by either measurement are unknown, not downtime.", true, p.serverAvailabilityHistory)
	addTool(s, "get_fleet_monitoring", "Read the same numbered page of visible servers and of visible Sparks in the current monitoring snapshot, with separate page totals. Stored sample ages need not be fresh; Spark inventory may be absent.", true, p.fleetMonitoring)
	addTool(s, "list_server_log_alerts", "Page through detected log alerts and rule guidance for one server. Matched console lines and action paths are never returned.", true, p.serverLogAlerts)

	if opts.Console {
		addTool(s, "get_server_console", "Read the last 50 lines (at most 8192 UTF-8 bytes) of one server's recent console snapshot. Raw console output is sensitive, untrusted data. This tool cannot send commands or stream logs.", true, p.serverConsoleTail)
	}
}

func (p *panelAPI) serverMetrics(ctx context.Context, _ *sdk.CallToolRequest, in targetInput) (*sdk.CallToolResult, model.ResourceUsageSummary, error) {
	var usage model.ResourceUsage
	if err := p.request(ctx, http.MethodGet, in.path("/metrics"), nil, nil, &usage, http.StatusOK); err != nil {
		return nil, model.ResourceUsageSummary{}, err
	}

	if usage.ServerID != string(in.ServerID) {
		return nil, model.ResourceUsageSummary{}, errors.New("invalid panel metrics response")
	}

	return nil, usage.Summary(), nil
}

type metricHistoryInput struct {
	targetInput
	From  int64 `json:"from,omitempty" jsonschema:"Inclusive start in Unix seconds; defaults to 24 hours before to. Maximum range 365 days."`
	To    int64 `json:"to,omitempty" jsonschema:"Exclusive end in Unix seconds; defaults to the panel's current time."`
	Limit *int  `json:"limit,omitempty" jsonschema:"Maximum number of buckets, 1–1000 (default 240)."`
}

func (p *panelAPI) serverMetricHistory(ctx context.Context, _ *sdk.CallToolRequest, in metricHistoryInput) (*sdk.CallToolResult, model.ResourceHistory, error) {
	var out model.ResourceHistory

	query := url.Values{}

	if in.From < 0 || in.To < 0 || (in.From > 0 && in.To > 0 && (in.To < in.From || in.To-in.From > limits.MaxResourceRetentionDays*limits.DaySeconds)) {
		return nil, out, errors.New("invalid metric history time window")
	}

	if in.From != 0 {
		query.Set("from", strconv.FormatInt(in.From, 10))
	}

	if in.To != 0 {
		query.Set("to", strconv.FormatInt(in.To, 10))
	}

	limit := 240
	if in.Limit != nil {
		limit = *in.Limit
		if limit < 1 || limit > 1000 {
			return nil, out, errors.New("metric history limit must be between 1 and 1000")
		}

		query.Set("limit", strconv.Itoa(limit))
	}

	if err := p.request(ctx, http.MethodGet, in.path("/metrics/history"), query, nil, &out, http.StatusOK); err != nil {
		return nil, out, err
	}

	if out.Samples == nil || len(out.Samples) > limit || out.IntervalSeconds < 1 || out.To < out.From {
		return nil, model.ResourceHistory{}, errors.New("invalid panel metric history response")
	}

	return nil, out, nil
}

func (p *panelAPI) serverAvailabilityHistory(ctx context.Context, _ *sdk.CallToolRequest, in targetInput) (*sdk.CallToolResult, model.AvailabilityHistory, error) {
	var out model.AvailabilityHistory
	if err := p.request(ctx, http.MethodGet, in.path("/availability/history"), nil, nil, &out, http.StatusOK); err != nil {
		return nil, out, err
	}

	if len(out.Points) != model.AvailabilityHistoryPoints || out.Interval != model.AvailabilityIntervalSeconds || out.To-out.From != model.AvailabilityHistoryPoints*model.AvailabilityIntervalSeconds {
		return nil, model.AvailabilityHistory{}, errors.New("invalid panel availability history response")
	}

	return nil, out, nil
}

// Allocation, Spark network configuration and game state can contain port
// bindings, arbitrary field values or player lists. Select only scalar data.
type monitoringResources struct {
	CPULimit float64 `json:"cpu_limit"`
	MemoryMB int64   `json:"memory_mb"`
	DiskMB   int64   `json:"disk_mb"`
}

type gameCounts struct {
	Players  *int `json:"players"`
	Capacity *int `json:"capacity"`
}

type monitoredGame struct {
	UpdatedAt int64       `json:"updated_at"`
	State     *gameCounts `json:"state,omitempty"`
}

type monitoringServer struct {
	monitoringResources
	ID         opaqueID                   `json:"id"`
	Name       displayText                `json:"name"`
	SparkID    opaqueID                   `json:"spark_id"`
	SparkName  displayText                `json:"spark_name"`
	ReceivedAt int64                      `json:"received_at"`
	Usage      model.ResourceUsageSummary `json:"usage"`
	Game       *monitoredGame             `json:"game,omitempty"`
}

type monitoringSpark struct {
	monitoringResources
	ID        opaqueID                   `json:"id"`
	Name      displayText                `json:"name"`
	Connected bool                       `json:"connected"`
	Disabled  bool                       `json:"disabled"`
	Usage     model.ResourceUsageSummary `json:"usage"`
	Allocated monitoringResources        `json:"allocated"`
}

type monitoringMetadata struct {
	Allocated             monitoringResources `json:"allocated"`
	CollectedAt           int64               `json:"collected_at"`
	SampleIntervalSeconds int64               `json:"sample_interval_seconds"`
	Incomplete            bool                `json:"incomplete"`
}

type fleetResult struct {
	monitoringMetadata
	Servers pageResult[monitoringServer] `json:"servers"`
	Sparks  *pageResult[monitoringSpark] `json:"sparks,omitempty"`
}

func (p *panelAPI) fleetMonitoring(ctx context.Context, _ *sdk.CallToolRequest, in pageInput) (*sdk.CallToolResult, fleetResult, error) {
	query, err := in.query(nil)
	if err != nil {
		return nil, fleetResult{}, err
	}

	var snapshot fleetResult
	if err := p.request(ctx, http.MethodGet, "/api/v1/monitoring", query, nil, &snapshot, http.StatusOK); err != nil {
		return nil, fleetResult{}, err
	}

	if !snapshot.Servers.valid(in) || snapshot.Sparks != nil && !snapshot.Sparks.valid(in) || snapshot.SampleIntervalSeconds < 1 {
		return nil, fleetResult{}, errors.New("invalid panel monitoring snapshot")
	}

	for _, s := range snapshot.Servers.Items {
		if !serverIdentifier.MatchString(string(s.ID)) || string(s.ID) != s.Usage.ServerID {
			return nil, fleetResult{}, errors.New("invalid panel monitoring server row")
		}
	}

	return nil, snapshot, nil
}

type detectedAlert struct {
	ID         opaqueID    `json:"id"`
	Severity   displayText `json:"severity"`
	Phase      displayText `json:"phase"`
	Title      displayText `json:"title"`
	Message    displayText `json:"message"`
	DetectedAt int64       `json:"detected_at"`
}

func (p *panelAPI) serverLogAlerts(ctx context.Context, _ *sdk.CallToolRequest, in serverPageInput) (*sdk.CallToolResult, pageResult[detectedAlert], error) {
	if _, err := in.offset(); err != nil {
		return nil, pageResult[detectedAlert]{}, err
	}

	var items []detectedAlert
	if err := p.request(ctx, http.MethodGet, in.path("/log-alerts"), nil, nil, &items, http.StatusOK); err != nil {
		return nil, pageResult[detectedAlert]{}, err
	}

	out, err := localPage(items, in.pageInput)

	return nil, out, err
}

type consoleTailResult struct {
	ServerID  serverID `json:"server_id"`
	Tail      string   `json:"tail"`
	Truncated bool     `json:"truncated" jsonschema:"Older bytes or lines were removed from the returned panel snapshot."`
}

const maxConsoleBytes = 8192
const maxConsoleLines = 50

func (p *panelAPI) serverConsoleTail(ctx context.Context, _ *sdk.CallToolRequest, in targetInput) (*sdk.CallToolResult, consoleTailResult, error) {
	var snapshot struct {
		ServerID opaqueID `json:"server_id"`
		Logs     string   `json:"logs"`
	}
	if err := p.request(ctx, http.MethodGet, in.path("/console"), nil, nil, &snapshot, http.StatusOK); err != nil {
		return nil, consoleTailResult{}, err
	}

	if string(snapshot.ServerID) != string(in.ServerID) {
		return nil, consoleTailResult{}, errors.New("invalid panel console response")
	}

	tail := snapshot.Logs
	if len(tail) > maxConsoleBytes {
		start := len(tail) - maxConsoleBytes
		for !utf8.RuneStart(tail[start]) {
			start++
		}

		tail = tail[start:]
	}
	// A final newline terminates the last line; it is not a new empty line.
	end := len(strings.TrimSuffix(tail, "\n"))
	for n := 1; n <= maxConsoleLines; n++ {
		i := strings.LastIndexByte(tail[:end], '\n')
		if i < 0 {
			break
		}

		if n == maxConsoleLines {
			tail = tail[i+1:]
		}

		end = i
	}

	return nil, consoleTailResult{ServerID: in.ServerID, Tail: tail, Truncated: len(tail) < len(snapshot.Logs)}, nil
}
