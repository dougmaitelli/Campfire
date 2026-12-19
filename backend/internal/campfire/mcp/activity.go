package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type activityInput struct {
	targetInput
	pageInput
	Kind   string            `json:"kind,omitempty" jsonschema:"Activity group: game, operations, or alert."`
	State  string            `json:"state,omitempty" jsonschema:"Panel activity state, such as running or failed."`
	Type   string            `json:"type,omitempty" jsonschema:"Game event type."`
	Search string            `json:"search,omitempty" jsonschema:"Text to search in visible activity."`
	From   int64             `json:"from,omitempty" jsonschema:"Inclusive Unix timestamp in seconds."`
	To     int64             `json:"to,omitempty" jsonschema:"Exclusive Unix timestamp in seconds."`
	Data   map[string]string `json:"data,omitempty" jsonschema:"Game event field filters keyed by field name."`
}

type activityEntryKey string

type activityDetailInput struct {
	targetInput
	Key activityEntryKey `json:"key" jsonschema:"Exact typed entry key from list_server_activity (for example operation:abc or game_event:42)."`
}

var activityID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Root entry prefixes come from events.ValidSourceKey. Notification rows are
// separate numeric keys; none of the suffixes may introduce another URL segment.
func (key activityEntryKey) valid() bool {
	kind, id, ok := strings.Cut(string(key), ":")
	if !ok || len(key) > 256 {
		return false
	}

	switch kind {
	case "game_event", "notification", "integration_message":
		n, err := strconv.ParseInt(id, 10, 64)
		return err == nil && n > 0 && strconv.FormatInt(n, 10) == id
	case "console_alert", "monitoring_alert", "crash", "operation", "job":
		return activityID.MatchString(id)
	default:
		return false
	}
}

type activityDetail struct {
	activitySummary
	NotificationCount int64 `json:"notification_count"`
	CanRetryOperation bool  `json:"can_retry_operation"`
	Job               *struct {
		jobProgress
		CanRetry  bool `json:"can_retry"`
		CanCancel bool `json:"can_cancel"`
	} `json:"job,omitempty"`
	Operation *struct {
		Action     displayText `json:"action"`
		State      displayText `json:"state"`
		ScheduleID opaqueID    `json:"schedule_id,omitempty"`
		RetryOf    opaqueID    `json:"retry_of,omitempty"`
		StartedAt  int64       `json:"started_at"`
		FinishedAt int64       `json:"finished_at"`
	} `json:"operation,omitempty"`
	Crash *struct {
		Reason   displayText `json:"reason"`
		ExitCode int         `json:"exit_code"`
		ExitedAt int64       `json:"exited_at"`
	} `json:"crash,omitempty"`
	Alert *struct {
		Phase      displayText `json:"phase"`
		Severity   displayText `json:"severity"`
		DetectedAt int64       `json:"detected_at"`
	} `json:"alert,omitempty"`
	MonitoringAlert *struct {
		Code     displayText `json:"code"`
		Kind     displayText `json:"kind"`
		Severity displayText `json:"severity"`
	} `json:"monitoring_alert,omitempty"`
	GameEvent *struct {
		Type       displayText `json:"type"`
		OccurredAt displayText `json:"occurred_at"`
	} `json:"game_event,omitempty"`
	Notification *struct {
		Attempts      int   `json:"attempts"`
		NextAttemptAt int64 `json:"next_attempt_at"`
		DeliveredAt   int64 `json:"delivered_at"`
		CanRetry      bool  `json:"can_retry"`
	} `json:"notification,omitempty"`
}

type auditInput struct {
	pageInput
	Action string `json:"action,omitempty" jsonschema:"Exact audit action (for example server.start)."`
	Target string `json:"target,omitempty" jsonschema:"Exact audit target (for example server:abc)."`
}

type auditSummary struct {
	ID         opaqueID    `json:"id"`
	UserID     *int64      `json:"user_id"`
	Username   displayText `json:"username"`
	APITokenID int64       `json:"api_token_id,omitempty"`
	Action     displayText `json:"action"`
	Target     displayText `json:"target"`
	Outcome    displayText `json:"outcome"`
	Status     int         `json:"status"`
	CreatedAt  int64       `json:"created_at"`
}

func (p *panelAPI) registerActivity(s *sdk.Server) {
	addTool(s, "list_server_activity", "Read a numbered page of visible activity for one server, newest first. Use an entry key with get_server_activity for details.", true, p.listActivity)
	addTool(s, "get_server_activity", "Read one visible activity entry, including safe operation outcomes and job progress when available.", true, p.getActivity)
	addTool(s, "list_audit", "Read a numbered page of panel audit metadata, newest first. Requires audit.view.", true, p.listAudit)
}

func (p *panelAPI) listActivity(ctx context.Context, _ *sdk.CallToolRequest, in activityInput) (*sdk.CallToolResult, pageResult[activitySummary], error) {
	q := url.Values{}

	if len(in.Data) > limits.GameFields || len(in.Search) > limits.GameFieldStringLength || len(in.Kind) > 32 || len(in.State) > 32 || in.Type != "" && !model.ValidGameEventType(in.Type) {
		return nil, pageResult[activitySummary]{}, errors.New("invalid activity filters")
	}

	for name, value := range in.Data {
		if !model.ValidGameEventType(name) || len(value) > limits.GameFieldStringLength {
			return nil, pageResult[activitySummary]{}, errors.New("invalid game data filter")
		}

		q.Set("data."+name, value)
	}

	for name, value := range map[string]string{"kind": in.Kind, "state": in.State, "type": in.Type, "search": in.Search} {
		if value != "" {
			q.Set(name, value)
		}
	}

	if in.From != 0 {
		q.Set("from", strconv.FormatInt(in.From, 10))
	}

	if in.To != 0 {
		q.Set("to", strconv.FormatInt(in.To, 10))
	}

	return readPage[activitySummary](ctx, p, in.path("/activity"), in.pageInput, q)
}

func (p *panelAPI) getActivity(ctx context.Context, _ *sdk.CallToolRequest, in activityDetailInput) (*sdk.CallToolResult, activityDetail, error) {
	var out activityDetail
	if !in.Key.valid() {
		return nil, out, errors.New("invalid activity entry key")
	}

	if err := p.request(ctx, http.MethodGet, in.path("/activity/"+string(in.Key)), nil, nil, &out, http.StatusOK); err != nil {
		return nil, activityDetail{}, err
	}

	if activityEntryKey(out.Key) != in.Key || out.Kind == "" {
		return nil, activityDetail{}, errors.New("invalid panel activity response")
	}

	return nil, out, nil
}

func (p *panelAPI) listAudit(ctx context.Context, _ *sdk.CallToolRequest, in auditInput) (*sdk.CallToolResult, pageResult[auditSummary], error) {
	if len(in.Action) > 256 || len(in.Target) > 512 {
		return nil, pageResult[auditSummary]{}, errors.New("audit filter too long")
	}

	q := url.Values{}
	if in.Action != "" {
		q.Set("action", in.Action)
	}

	if in.Target != "" {
		q.Set("target", in.Target)
	}

	return readPage[auditSummary](ctx, p, "/api/v1/audit", in.pageInput, q)
}
