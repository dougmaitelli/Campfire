package database

import "time"

// ConsoleSnippet is a named command shared by one server's console writers.
type ConsoleSnippet struct {
	ID       int64  `json:"id" gorm:"primaryKey"`
	ServerID string `json:"-" gorm:"uniqueIndex:uidx_console_snippets_server_name"`
	Server   Server `json:"-" gorm:"constraint:OnDelete:CASCADE"`
	Name     string `json:"name" gorm:"uniqueIndex:uidx_console_snippets_server_name"`
	Command  string `json:"command"`
}

// ConsoleHistory records a console submission and its operator.
type ConsoleHistory struct {
	ID        int64     `json:"id" gorm:"primaryKey;index:idx_console_histories_server_id,priority:2"`
	ServerID  string    `json:"-" gorm:"index:idx_console_histories_server_id,priority:1"`
	Server    Server    `json:"-" gorm:"constraint:OnDelete:CASCADE"`
	Username  string    `json:"username"`
	Command   string    `json:"command"`
	CreatedAt time.Time `json:"created_at"`
}
