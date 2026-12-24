// Package database owns SQLite and PostgreSQL setup and the release schema.
package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Database owns the ORM and its underlying connection pool.
type Database struct {
	orm *gorm.DB
	sql *sql.DB
}

// Open accepts a SQLite file path or a postgres:// / postgresql:// URL.
// It initializes the same transactional baseline schema on either backend.
func Open(ctx context.Context, source string) (*Database, error) {
	driver, err := dialector(source)
	if err != nil {
		return nil, err
	}

	orm, err := gorm.Open(driver, &gorm.Config{
		Logger:               logger.Default.LogMode(logger.Silent),
		TranslateError:       true,
		DisableAutomaticPing: true,
	})
	if err != nil {
		if driver.Name() == "postgres" {
			return nil, errors.New("open PostgreSQL database: invalid connection configuration")
		}

		return nil, fmt.Errorf("open database: %w", err)
	}

	pool, err := orm.DB()
	if err != nil {
		return nil, fmt.Errorf("access database pool: %w", err)
	}

	if driver.Name() == "postgres" {
		if err := registerWriteLocks(orm); err != nil {
			_ = pool.Close()

			return nil, fmt.Errorf("initialize database transactions: %w", err)
		}

		pool.SetMaxOpenConns(10)
		pool.SetMaxIdleConns(2)
		pool.SetConnMaxLifetime(30 * time.Minute)
	} else {
		pool.SetMaxOpenConns(1)
		pool.SetMaxIdleConns(1)
	}

	pingContext, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if err := pool.PingContext(pingContext); err != nil {
		_ = pool.Close()

		// Driver errors can contain the connection URL and its password.
		return nil, errors.New("connect to database: connection failed; check database configuration and availability")
	}

	db := &Database{orm: orm, sql: pool}
	if err := migrate(orm.WithContext(ctx)); err != nil {
		_ = pool.Close()
		return nil, err
	}

	return db, nil
}

// ValidateSource checks database source syntax without creating directories or
// opening a connection. Driver-specific options are checked by Open.
func ValidateSource(source string) error {
	if isPostgres(source) {
		parsed, err := url.Parse(source)
		if err != nil || parsed.Host == "" || parsed.Path == "" || parsed.Path == "/" || parsed.Fragment != "" {
			return errors.New("invalid PostgreSQL URL: expected postgres://USER:PASSWORD@HOST:PORT/DATABASE")
		}

		return nil
	}

	if strings.TrimSpace(source) == "" || strings.Contains(source, "://") {
		return errors.New("database must be a SQLite file path or PostgreSQL URL")
	}

	return nil
}

func isPostgres(source string) bool {
	return strings.HasPrefix(source, "postgres://") || strings.HasPrefix(source, "postgresql://")
}

func dialector(source string) (gorm.Dialector, error) {
	if err := ValidateSource(source); err != nil {
		return nil, err
	}

	if isPostgres(source) {
		return postgres.Open(source), nil
	}

	absolute, err := filepath.Abs(source)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(absolute), 0700); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}

	dsn := (&url.URL{Scheme: "file", Path: absolute}).String() + "?_busy_timeout=5000&_foreign_keys=on&_journal_mode=WAL&_txlock=immediate"

	return sqlite.Open(dsn), nil
}

// ORM returns the shared ORM for repositories.
func (d *Database) ORM() *gorm.DB {
	return d.orm
}

// Close releases the underlying connection pool.
func (d *Database) Close() error {
	return d.sql.Close()
}
