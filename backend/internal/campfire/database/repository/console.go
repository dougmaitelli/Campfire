package repository

import (
	"context"
	"errors"

	"campfire/internal/campfire/database"

	"gorm.io/gorm"
)

const consoleHistoryLimit = 100

// ConsoleSnippetLimit bounds the shared snippet list per server.
const ConsoleSnippetLimit = 100

// ErrSnippetLimit indicates that adding a snippet would exceed the server limit.
var ErrSnippetLimit = errors.New("server snippet limit reached")

// ErrSnippetNameTaken indicates a duplicate name within the server library.
var ErrSnippetNameTaken = errors.New("a snippet with that name already exists")

// ConsoleSnippets lists a server's saved commands in name order.
func (r *ServerRepository) ConsoleSnippets(ctx context.Context, id string) ([]database.ConsoleSnippet, error) {
	rows := []database.ConsoleSnippet{}
	err := r.db.WithContext(ctx).Where("server_id = ?", id).Order("name").Find(&rows).Error

	return rows, err
}

// AddConsoleSnippet checks capacity and inserts the snippet atomically.
func (r *ServerRepository) AddConsoleSnippet(ctx context.Context, row *database.ConsoleSnippet) error {
	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&database.ConsoleSnippet{}).Where("server_id = ?", row.ServerID).Count(&count).Error; err != nil {
			return err
		}

		if count >= ConsoleSnippetLimit {
			return ErrSnippetLimit
		}

		return tx.Create(row).Error
	})
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return ErrSnippetNameTaken
	}

	return err
}

// DeleteConsoleSnippet removes a snippet only from the specified server.
func (r *ServerRepository) DeleteConsoleSnippet(ctx context.Context, id string, snippet int64) error {
	return r.db.WithContext(ctx).Where("server_id = ? AND id = ?", id, snippet).Delete(&database.ConsoleSnippet{}).Error
}

// ConsoleHistory returns recent commands for one server, newest first.
func (r *ServerRepository) ConsoleHistory(ctx context.Context, id string) ([]database.ConsoleHistory, error) {
	rows := []database.ConsoleHistory{}
	err := r.db.WithContext(ctx).Where("server_id = ?", id).Order("id DESC").Limit(consoleHistoryLimit).Find(&rows).Error

	return rows, err
}

// RecordConsole appends a command and prunes older entries in one transaction.
func (r *ServerRepository) RecordConsole(ctx context.Context, row *database.ConsoleHistory) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		if err := tx.Create(row).Error; err != nil {
			return err
		}

		oldest := tx.Model(&database.ConsoleHistory{}).Select("id").Where("server_id = ?", row.ServerID).Order("id DESC").Offset(consoleHistoryLimit - 1).Limit(1)

		return tx.Where("server_id = ? AND id < (?)", row.ServerID, oldest).Delete(&database.ConsoleHistory{}).Error
	})
}
