package repository

import (
	"campfire/internal/campfire/database"
	"campfire/internal/shared/model"
	"context"
)

// PersonalAction intentionally omits actor, credentials, content and raw error details.
type PersonalAction struct {
	ID        string             `json:"id"`
	Action    model.AuditAction  `json:"action"`
	Target    string             `json:"target"`
	Outcome   model.AuditOutcome `json:"outcome"`
	CreatedAt int64              `json:"created_at"`
}

// PersonalHistory reads only the signed-in account's retained, attributed rows.
func (r *ActivityRepository) PersonalHistory(ctx context.Context, userID int64, since int64) ([]PersonalAction, error) {
	items := []PersonalAction{}
	err := r.db.WithContext(ctx).Model(&database.AuditEvent{}).Select("id,action,target,outcome,created_at").Where("user_id = ? AND created_at >= ?", userID, since).Order("created_at DESC, id DESC").Limit(50).Scan(&items).Error

	return items, err
}
