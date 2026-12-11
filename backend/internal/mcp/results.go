package mcp

import (
	"encoding/json"
	"errors"
	"unicode/utf8"

	"campfire/internal/shared/model"
)

// Only the fields declared here cross the tool boundary. In particular, server
// configuration, logs, raw error messages and delivery destinations never do.
// Cap display text in bytes without splitting a UTF-8 code point; make the
// truncation visible rather than presenting a partial message as complete.
const maxDisplayBytes = 512

type displayText string

func (s *displayText) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, (*string)(s)); err != nil {
		return err
	}

	if len(*s) > maxDisplayBytes {
		const ellipsis = "…"

		end := maxDisplayBytes - len(ellipsis)
		for !utf8.RuneStart((*s)[end]) {
			end--
		}

		*s = (*s)[:end] + ellipsis
	}

	return nil
}

// Unlike display text, an identifier is not useful if truncated.
type opaqueID string

func (id *opaqueID) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, (*string)(id)); err != nil {
		return err
	}

	if len(*id) > 256 {
		return errors.New("panel identifier is too long")
	}

	return nil
}

type serverSummary struct {
	ID     string      `json:"id"`
	Name   displayText `json:"name"`
	Status displayText `json:"status" jsonschema:"Cached state; use get_server_status for a live reading."`
}

type statusFields struct {
	ServerID       serverID    `json:"server_id"`
	State          displayText `json:"state"`
	Ready          bool        `json:"ready"`
	Busy           bool        `json:"busy"`
	OperationID    opaqueID    `json:"operation_id,omitempty"`
	Operation      displayText `json:"operation,omitempty"`
	OperationState displayText `json:"operation_state,omitempty"`
}

type statusResult struct {
	statusFields
	HasError  bool                   `json:"has_error" jsonschema:"The runtime reported an error message or code, even if the code is unrecognized."`
	ErrorCode model.RuntimeErrorCode `json:"error_code,omitempty" jsonschema:"Known runtime error code; raw diagnostic text is never returned."`
}

// Panel-only diagnostic data must not become part of the MCP output schema.
type panelStatus struct {
	statusFields
	Error     string                 `json:"error"`
	ErrorCode model.RuntimeErrorCode `json:"error_code"`
}

func (s panelStatus) result() statusResult {
	out := statusResult{statusFields: s.statusFields, HasError: s.Error != "" || s.ErrorCode != ""}
	switch s.ErrorCode {
	case model.RuntimeOperationFailed, model.RuntimeOperationInterrupted, model.RuntimeDockerFailed,
		model.RuntimeInstallerFailed, model.RuntimeQuotaUnavailable:
		out.ErrorCode = s.ErrorCode
	}

	return out
}

type powerReceipt struct {
	ServerID       serverID    `json:"server_id"`
	Action         powerAction `json:"action"`
	Dispatched     bool        `json:"dispatched" jsonschema:"The panel accepted the action; completion and readiness have not been verified."`
	OperationID    opaqueID    `json:"operation_id,omitempty"`
	OperationState displayText `json:"operation_state,omitempty"`
}

type activitySummary struct {
	Key       opaqueID    `json:"key"`
	Kind      displayText `json:"kind"`
	Title     displayText `json:"title"`
	State     displayText `json:"state"`
	CreatedAt int64       `json:"created_at"`
}

type notificationSummary struct {
	ID         int64       `json:"id"`
	TargetType displayText `json:"target_type"`
	TargetID   opaqueID    `json:"target_id"`
	Kind       displayText `json:"kind"`
	Severity   displayText `json:"severity"`
	Title      displayText `json:"title"`
	Body       displayText `json:"body"`
	CreatedAt  int64       `json:"created_at"`
	ReadAt     int64       `json:"read_at"`
}

type pageMetadata struct {
	Page       pageNumber `json:"page"`
	PageSize   pageSize   `json:"page_size"`
	TotalItems int64      `json:"total_items"`
	TotalPages int64      `json:"total_pages"`
}

type pageResult[T any] struct {
	Items      []T          `json:"items"`
	Pagination pageMetadata `json:"pagination"`
}
