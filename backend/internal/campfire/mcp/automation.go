package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"campfire/internal/shared/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const schedulesPath = "/api/v1/schedules"

type scheduleSummary struct {
	ID               opaqueID    `json:"id"`
	ServerID         opaqueID    `json:"server_id"`
	Name             displayText `json:"name"`
	Action           displayText `json:"action"`
	Enabled          bool        `json:"enabled"`
	OnlyWhenRunning  bool        `json:"only_when_running"`
	BackupMode       displayText `json:"backup_mode"`
	BackupStopServer bool        `json:"backup_stop_server"`
	CronExpression   displayText `json:"cron_expression"`
	TimeZone         displayText `json:"time_zone"`
	NextRunAt        int64       `json:"next_run_at"`
	CreatedAt        int64       `json:"created_at"`
}

type executionInput struct {
	targetInput
	pageInput
	ScheduleID serverID `json:"schedule_id,omitempty" jsonschema:"Limit to one exact schedule ID."`
}

type executionSummary struct {
	ID         opaqueID    `json:"id"`
	ServerID   opaqueID    `json:"server_id"`
	ScheduleID opaqueID    `json:"schedule_id"`
	Recurring  bool        `json:"recurring"`
	RetryOf    opaqueID    `json:"retry_of"`
	Action     displayText `json:"action"`
	State      displayText `json:"state"`
	CreatedAt  int64       `json:"created_at"`
	StartedAt  int64       `json:"started_at"`
	FinishedAt int64       `json:"finished_at"`
}

// jobProgress is shared by the list and activity detail so a saved checkpoint
// is never mistaken for live progress while its Spark is disconnected.
type jobProgress struct {
	Status           displayText `json:"status"`
	Step             displayText `json:"step"`
	TransferredBytes int64       `json:"transferred_bytes"`
	TotalBytes       int64       `json:"total_bytes"`
	WaitingForSparks []opaqueID  `json:"waiting_for_sparks"`
	UpdatedAt        int64       `json:"updated_at"`
	FinishedAt       *int64      `json:"finished_at"`
}

type jobSummary struct {
	jobProgress
	ID             opaqueID    `json:"id"`
	Type           displayText `json:"type"`
	SourceServerID opaqueID    `json:"source_server_id"`
	TargetServerID opaqueID    `json:"target_server_id"`
	CreatedAt      int64       `json:"created_at"`
}

type createScheduleInput struct {
	targetInput
	Name             string             `json:"name" jsonschema:"Schedule name (1–100 characters)."`
	Action           model.ServerAction `json:"action" jsonschema:"One of start, stop, restart (power opt-in), or backup (backup creation opt-in)."`
	Enabled          bool               `json:"enabled" jsonschema:"Explicitly choose whether this schedule may dispatch work."`
	OnlyWhenRunning  bool               `json:"only_when_running,omitempty" jsonschema:"Run only when the server is running."`
	BackupMode       model.BackupMode   `json:"backup_mode,omitempty" jsonschema:"Backup actions only: full (default) or savedata."`
	BackupStopServer bool               `json:"backup_stop_server,omitempty" jsonschema:"Backup actions only: stop the server during backup (requires power opt-in)."`
	CronExpression   string             `json:"cron_expression,omitempty" jsonschema:"Recurring trigger: five-field cron expression. Do not also set next_run_at."`
	NextRunAt        int64              `json:"next_run_at,omitempty" jsonschema:"One-time trigger: positive Unix seconds, in the future if enabled."`
	TimeZone         string             `json:"time_zone,omitempty" jsonschema:"Named time zone for the schedule (defaults to UTC)."`
}

func (p *panelAPI) registerAutomation(s *sdk.Server, opts toolOptions) {
	addTool(s, "list_schedules", "List one page of visible schedule definitions for an explicit server, with timing, time zone and enabled state. Times are Unix seconds. Console command text is excluded.", true, p.listSchedules)
	addTool(s, "list_schedule_executions", "List a panel page of execution history for one server, optionally filtered by schedule ID. Times are Unix seconds; zero means not started or finished.", true, p.listExecutions)
	addTool(s, "list_server_jobs", "List a panel page of visible copy and transfer jobs for one server, with status, step and byte progress. Times are Unix seconds; unfinished jobs have a null finish time.", true, p.listServerJobs)

	if opts.CreateSchedule && (opts.Power || opts.CreateBackup) {
		addTool(s, "create_schedule", "Create a one-time or recurring schedule. Confirm the target, action, enabled state and timing with the user. Start/stop/restart require power opt-in; backup requires backup creation opt-in and additionally power opt-in if stopping the server. No commands or kill. A created schedule is not a completed execution.", false, p.createSchedule(opts))
	}
}

func (p *panelAPI) listSchedules(ctx context.Context, _ *sdk.CallToolRequest, in serverPageInput) (*sdk.CallToolResult, pageResult[scheduleSummary], error) {
	var items []scheduleSummary
	if err := p.request(ctx, http.MethodGet, schedulesPath, url.Values{"server_id": {string(in.ServerID)}}, nil, &items, http.StatusOK); err != nil {
		return nil, pageResult[scheduleSummary]{}, err
	}

	page, err := localPage(items, in.pageInput)

	return nil, page, err
}

func (p *panelAPI) listExecutions(ctx context.Context, _ *sdk.CallToolRequest, in executionInput) (*sdk.CallToolResult, pageResult[executionSummary], error) {
	query := url.Values{"server_id": {string(in.ServerID)}}
	if in.ScheduleID != "" {
		query.Set("schedule_id", string(in.ScheduleID))
	}

	return readPage[executionSummary](ctx, p, schedulesPath+"/executions", in.pageInput, query)
}

func (p *panelAPI) listServerJobs(ctx context.Context, _ *sdk.CallToolRequest, in serverPageInput) (*sdk.CallToolResult, pageResult[jobSummary], error) {
	return readPage[jobSummary](ctx, p, in.path("/jobs"), in.pageInput, nil)
}

func (p *panelAPI) createSchedule(opts toolOptions) sdk.ToolHandlerFor[createScheduleInput, scheduleSummary] {
	return func(ctx context.Context, _ *sdk.CallToolRequest, in createScheduleInput) (*sdk.CallToolResult, scheduleSummary, error) {
		var out scheduleSummary

		switch in.Action {
		case model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart:
			if !opts.Power {
				return nil, out, errors.New("power schedules require the power capability")
			}

			if in.BackupMode != "" || in.BackupStopServer {
				return nil, out, errors.New("backup options require the backup action")
			}
		case model.ServerActionBackup:
			if in.BackupStopServer && !opts.Power {
				return nil, out, errors.New("stopping the server during a scheduled backup requires the power capability")
			}

			if !opts.CreateBackup {
				return nil, out, errors.New("backup schedules require the create-backup capability")
			}
		default:
			return nil, out, errors.New("schedule action must be start, stop, restart or backup")
		}

		recurring := strings.TrimSpace(in.CronExpression) != ""
		if (!recurring && in.NextRunAt <= 0) || (recurring && in.NextRunAt != 0) {
			return nil, out, errors.New("provide exactly one trigger: cron_expression or positive next_run_at in Unix seconds")
		}

		if err := p.request(ctx, http.MethodPost, schedulesPath, nil, in, &out, http.StatusCreated); err != nil {
			return nil, scheduleSummary{}, err
		}

		if !serverIdentifier.MatchString(string(out.ID)) || out.ServerID != opaqueID(in.ServerID) || out.Action != displayText(in.Action) {
			return nil, scheduleSummary{}, &panelError{status: http.StatusCreated, message: "invalid panel schedule creation response", unknown: true}
		}

		return nil, out, nil
	}
}
