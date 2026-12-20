package cli

import (
	"flag"
	"path/filepath"
	"strings"

	"campfire/internal/shared/settings"
)

func registerDatabaseFlag(flags *flag.FlagSet) *string {
	return settings.CampfireDatabase.String(flags, "data/panel.db", "SQLite path or PostgreSQL URL")
}

func registerDataDirFlag(flags *flag.FlagSet) *string {
	return settings.CampfireData.String(flags, "", "persistent state directory; defaults beside SQLite or ./data for PostgreSQL")
}

func stateDirectory(source, configured string) string {
	if configured != "" {
		return configured
	}

	if strings.HasPrefix(source, "postgres://") || strings.HasPrefix(source, "postgresql://") {
		return "data"
	}

	return filepath.Dir(source)
}
