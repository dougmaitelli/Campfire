package repository

import (
	"strings"

	"gorm.io/gorm"
)

// jsonText projects a fixed field path from a JSON column. Column and field
// names are SQL fragments supplied by repository code, never request data.
func jsonText(db *gorm.DB, column string, fields ...string) string {
	if db.Name() == "postgres" {
		return "COALESCE(CAST(" + column + " AS JSONB)#>>'{" + strings.Join(fields, ",") + "}', '')"
	}

	return "COALESCE(json_extract(" + column + ", '$." + strings.Join(fields, ".") + "'), '')"
}
