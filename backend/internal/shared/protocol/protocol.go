// Package protocol defines the versioned messages exchanged by Campfire and Spark.
package protocol

import (
	"time"

	"campfire/internal/shared/model"
)

// ProtocolVersion versions the shared handshake, message envelopes, correlation,
// and error semantics. Bump it for incompatible changes to that common contract;
// individual feature changes are versioned through capabilities instead.
const ProtocolVersion = 1

// MinimumProtocolVersion bounds wire compatibility, not feature availability.
const MinimumProtocolVersion = 1

// MessageType identifies the envelope's handshake, control, or stream message.
type MessageType string

// Message types describe the shared wire envelope independently of capabilities.
const (
	MessageTypeHello        MessageType = "hello"
	MessageTypeWelcome      MessageType = "welcome"
	MessageTypeHeartbeat    MessageType = "heartbeat"
	MessageTypeCommand      MessageType = "command"
	MessageTypeResponse     MessageType = "response"
	MessageTypeConsole      MessageType = "console"
	MessageTypeConsoleOpen  MessageType = "console.open"
	MessageTypeConsoleClose MessageType = "console.close"
	MessageTypeConsoleAck   MessageType = "console.ack"
	MessageTypeGamePublish  MessageType = "game.publish"
	MessageTypeGameAck      MessageType = "game.ack"
)

// CommandName identifies an explicitly supported agent operation.
type CommandName string

// ConfigureServer stores desired server configuration without executing it.
const ConfigureServer CommandName = "server.configure"

// ServerAction requests a lifecycle operation or status inspection.
const ServerAction CommandName = "server.action"

// ServerFiles invokes contained game data file management.
const ServerFiles CommandName = "server.files"

// ServerJob moves one fenced archive through the authenticated session.
const ServerJob CommandName = "server.job"

// UpdateSpark replaces the agent executable with the verified panel build.
const UpdateSpark CommandName = "spark.update"

// ReinstallSpark replaces the agent executable regardless of its current version.
const ReinstallSpark CommandName = "spark.reinstall"

// DiagnoseSpark reads a bounded snapshot without modifying the node.
const DiagnoseSpark CommandName = "spark.diagnostics"

// PruneSpark removes unused Campfire Docker resources on a node.
const PruneSpark CommandName = "spark.prune"

// SparkUpdateInfo lets the running agent verify a staged binary's compatibility.
type SparkUpdateInfo struct {
	Version         string `json:"version"`
	MinimumProtocol int    `json:"minimum_protocol"`
	Protocol        int    `json:"protocol"`
}

// Command is a correlated, bounded-lifetime request.
type Command struct {
	ID           string                `json:"id"`
	Name         CommandName           `json:"name"`
	Deadline     time.Time             `json:"deadline"`
	Deployment   *model.Deployment     `json:"deployment,omitempty"`
	Runtime      *model.RuntimeRequest `json:"runtime,omitempty"`
	Files        *model.FileRequest    `json:"files,omitempty"`
	Job          *model.JobRequest     `json:"job,omitempty"`
	SparkVersion string                `json:"spark_version,omitempty"`
}

// CommandError describes a failed operation independently of transport failure.
type CommandError struct {
	Code    CommandErrorCode `json:"code"`
	Message string           `json:"message"`
}

func (e *CommandError) Error() string { return string(e.Code) + ": " + e.Message }

// CommandResponse completes exactly one request on the originating session.
type CommandResponse struct {
	Diagnostics  *model.SparkDiagnostics     `json:"diagnostics,omitempty"`
	Prune        *model.PruneResult          `json:"prune,omitempty"`
	ID           string                      `json:"id"`
	Receipt      *model.ConfigurationReceipt `json:"receipt,omitempty"`
	Error        *CommandError               `json:"error,omitempty"`
	Status       *model.RuntimeStatus        `json:"status,omitempty"`
	Files        *model.FileResult           `json:"files,omitempty"`
	Job          *model.JobResult            `json:"job,omitempty"`
	SparkVersion string                      `json:"spark_version,omitempty"`
}

// HasExactlyOneResult checks the result union independently of request correlation.
func (response CommandResponse) HasExactlyOneResult() bool {
	count := 0
	if response.Diagnostics != nil {
		count++
	}

	if response.Prune != nil {
		count++
	}

	if response.SparkVersion != "" {
		count++
	}

	if response.Job != nil {
		count++
	}

	if response.Files != nil {
		count++
	}

	if response.Error != nil {
		count++
	}

	if response.Receipt != nil {
		count++
	}

	if response.Status != nil {
		count++
	}

	return count == 1
}

// Enrollment returns a signed identity after consuming a bootstrap token.
type Enrollment struct {
	ID          string `json:"id"`
	Certificate []byte `json:"certificate"`
	CA          []byte `json:"ca"`
}

// Message carries versioned agent handshake and heartbeat data.
type Message struct {
	MinimumProtocol int              `json:"minimum_protocol,omitempty"`
	Capabilities    []string         `json:"capabilities,omitempty"`
	Type            MessageType      `json:"type"`
	Protocol        int              `json:"protocol"`
	SparkID         string           `json:"spark_id,omitempty"`
	Hostname        string           `json:"hostname,omitempty"`
	Version         string           `json:"version,omitempty"`
	Command         *Command         `json:"command,omitempty"`
	Response        *CommandResponse `json:"response,omitempty"`
	Console         *ConsoleFrame    `json:"console,omitempty"`
	Game            *GameFrame       `json:"game,omitempty"`
	GameAck         *GameAck         `json:"game_ack,omitempty"`
}

// GameFrame binds a local publication to Spark's authenticated server identity.
type GameFrame struct {
	ID          string                `json:"id"`
	ServerID    string                `json:"server_id"`
	Publication model.GamePublication `json:"publication"`
}

// GameAck confirms ingestion. With CapabilityGameIntegration an event acknowledgement
// follows the database commit; external delivery is a separate concern.
type GameAck struct {
	ID    string        `json:"id"`
	Error *CommandError `json:"error,omitempty"`
}

// ConsoleFrame identifies one bounded console stream message on its originating session.
type ConsoleFrame struct {
	SparkLogs bool               `json:"spark_logs,omitempty"`
	ID        string             `json:"id"`
	ServerID  string             `json:"server_id"`
	Event     model.ConsoleEvent `json:"event"`
}
