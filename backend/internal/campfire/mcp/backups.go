package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"campfire/internal/shared/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type createBackupInput struct {
	targetInput
	Mode model.BackupMode `json:"mode" jsonschema:"Archive the full installation or only its declared save data."`
}

type backupSummary struct {
	ID          opaqueID    `json:"id,omitempty"`
	Name        displayText `json:"name"`
	DisplayName displayText `json:"display_name,omitempty"`
	Mode        displayText `json:"mode"`
	ModifiedAt  time.Time   `json:"modified_at"`
	Size        int64       `json:"size" jsonschema:"Archive size in bytes."`
	Local       bool        `json:"local"`
	Remote      *bool       `json:"remote,omitempty"`
	Pinned      *bool       `json:"pinned,omitempty"`
	Portable    bool        `json:"portable"`
	State       displayText `json:"state,omitempty"`
}

// Without the catalog, the panel lists local Spark files: mode is then a
// numeric Unix permission mask and backup_mode identifies the archive mode.
func (b *backupSummary) UnmarshalJSON(data []byte) error {
	type fields backupSummary

	row := struct {
		*fields
		Mode       json.RawMessage `json:"mode"`
		BackupMode displayText     `json:"backup_mode"`
		Kind       string          `json:"kind"`
	}{fields: (*fields)(b)}
	if err := json.Unmarshal(data, &row); err != nil {
		return err
	}

	if row.Kind == "file" {
		b.Local, b.Mode = true, row.BackupMode
	} else if len(row.Mode) != 0 {
		if err := json.Unmarshal(row.Mode, &b.Mode); err != nil {
			return err
		}
	}

	if b.Mode == "" {
		b.Mode = displayText(model.BackupModeFull)
	}

	return nil
}

type backupRetention struct {
	LocalPreset      displayText `json:"local_preset,omitempty"`
	RemotePreset     displayText `json:"remote_preset,omitempty"`
	LocalKeepLast    int         `json:"local_keep_last"`
	LocalMaxAgeDays  int         `json:"local_max_age_days"`
	RemoteKeepLast   int         `json:"remote_keep_last"`
	RemoteMaxAgeDays int         `json:"remote_max_age_days"`
}

type backupPolicy struct {
	backupRetention
	Storage  displayText     `json:"storage"`
	Savedata backupRetention `json:"savedata"`
}

type backupPolicyResult struct {
	Policy      backupPolicy `json:"policy"`
	S3Available bool         `json:"s3_available"`
}

type backupReceipt struct {
	ServerID       serverID         `json:"server_id"`
	Mode           model.BackupMode `json:"mode"`
	Dispatched     bool             `json:"dispatched" jsonschema:"Accepted by the panel; the archive may not yet exist."`
	OperationID    opaqueID         `json:"operation_id,omitempty"`
	OperationState displayText      `json:"operation_state,omitempty"`
}

func (p *panelAPI) registerBackups(s *sdk.Server, opts toolOptions) {
	addTool(s, "list_server_backups", "List a numbered page of backups for one server, with archive sizes, modification times and available catalog metadata.", true, p.listServerBackups)
	addTool(s, "get_backup_policy", "Read backup storage and local/remote retention for full and savedata archives. Stopping for capture is a per-schedule option, not a retention policy; manual backup dispatch does not request a stop.", true, p.getBackupPolicy)

	if opts.CreateBackup {
		addTool(s, "create_backup", "Dispatch a backup to one explicit server without requesting a stop. Confirm the target and mode: capture consumes storage, may upload data and apply retention to older backups. Acceptance is not completion. Check status, activity or backups before considering another dispatch.", false, p.createBackup)
	}
}

func (p *panelAPI) listServerBackups(ctx context.Context, _ *sdk.CallToolRequest, in serverPageInput) (*sdk.CallToolResult, pageResult[backupSummary], error) {
	var response struct {
		ServerID serverID        `json:"server_id"`
		Entries  []backupSummary `json:"entries"`
	}
	if err := p.request(ctx, http.MethodGet, in.path("/backups"), nil, nil, &response, http.StatusOK); err != nil {
		return nil, pageResult[backupSummary]{}, err
	}

	if response.ServerID != in.ServerID {
		return nil, pageResult[backupSummary]{}, errors.New("invalid panel backup list response")
	}

	page, err := localPage(response.Entries, in.pageInput)

	return nil, page, err
}

func (p *panelAPI) getBackupPolicy(ctx context.Context, _ *sdk.CallToolRequest, in targetInput) (*sdk.CallToolResult, backupPolicyResult, error) {
	var out backupPolicyResult
	if err := p.request(ctx, http.MethodGet, in.path("/backup-policy"), nil, nil, &out, http.StatusOK); err != nil {
		return nil, backupPolicyResult{}, err
	}

	if out.Policy.Storage == "" {
		return nil, backupPolicyResult{}, errors.New("invalid panel backup policy response")
	}

	return nil, out, nil
}

func (p *panelAPI) createBackup(ctx context.Context, _ *sdk.CallToolRequest, in createBackupInput) (*sdk.CallToolResult, backupReceipt, error) {
	var status statusFields

	body := struct {
		Action     model.ServerAction `json:"action"`
		BackupMode model.BackupMode   `json:"backup_mode"`
	}{model.ServerActionBackup, in.Mode}
	if err := p.request(ctx, http.MethodPost, in.path("/actions"), nil, body, &status, http.StatusAccepted); err != nil {
		return nil, backupReceipt{}, err
	}

	if status.ServerID != in.ServerID || status.State == "" {
		return nil, backupReceipt{}, &panelError{status: http.StatusAccepted, message: "invalid panel backup dispatch response", unknown: true}
	}

	out := backupReceipt{ServerID: in.ServerID, Mode: in.Mode, Dispatched: true}
	if status.Operation == "backup" {
		out.OperationID, out.OperationState = status.OperationID, status.OperationState
	}

	return nil, out, nil
}
