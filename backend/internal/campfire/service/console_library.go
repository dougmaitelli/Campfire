package service

import (
	"context"
	"errors"
	"strings"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/validation"
)

// ConsoleStore persists per-server command snippets and recent submissions.
type ConsoleStore interface {
	ConsoleSnippets(context.Context, string) ([]database.ConsoleSnippet, error)
	AddConsoleSnippet(context.Context, *database.ConsoleSnippet) error
	DeleteConsoleSnippet(context.Context, string, int64) error
	ConsoleHistory(context.Context, string) ([]database.ConsoleHistory, error)
	RecordConsole(context.Context, *database.ConsoleHistory) error
}

// ConsoleLibrary provides access to the per-server command library.
func (s *ServerService) ConsoleLibrary() ConsoleStore { return s.store }

// SaveSnippet validates a named single-line command before storing it.
func (s *ServerService) SaveSnippet(ctx context.Context, id, name, command string) (*database.ConsoleSnippet, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 128 || strings.TrimSpace(command) == "" || len(command) > 4096 || strings.ContainsAny(command, "\r\n\x00") {
		return nil, validation.Detail(ErrInvalidServer, "provide a snippet name (up to 128 bytes) and a single-line command (up to 4096 bytes)")
	}

	row := &database.ConsoleSnippet{ServerID: id, Name: name, Command: command}
	if err := s.store.AddConsoleSnippet(ctx, row); err != nil {
		if errors.Is(err, repository.ErrSnippetLimit) {
			return nil, validation.Detail(ErrInvalidServer, "a server can have at most %d snippets; delete an existing snippet first", repository.ConsoleSnippetLimit)
		}

		if errors.Is(err, repository.ErrSnippetNameTaken) {
			return nil, validation.Detail(ErrInvalidServer, "a snippet with that name already exists")
		}

		return nil, err
	}

	return row, nil
}
