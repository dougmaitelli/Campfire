package repository

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/events"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

func (*EventPublisher) auditEvent(_ context.Context, tx *gorm.DB, event events.Event, at time.Time, _ *EventPublication) (bool, error) {
	var row database.AuditEvent

	switch event := event.(type) {
	case events.SparkPortsAllocated:
		bindings := make([]string, 0, len(event.Added))
		for _, a := range event.Added {
			bindings = append(bindings, net.JoinHostPort(a.BindIP, strconv.Itoa(a.Start))+"/"+string(a.Protocol))
		}

		row = database.AuditEvent{ID: rand.Text(), UserID: &event.UserID, Username: event.Username, APITokenID: event.APITokenID, Action: audit.ResourceAction("spark", "ports.allocate"), Target: "spark:" + event.SparkID + " server:" + event.ServerID + " " + strings.Join(bindings, ", "), Outcome: audit.Succeeded, CreatedAt: at.Unix()}
	case events.OperationFinished:
		var actorID *int64

		if event.UserID != 0 {
			var user database.User

			err := tx.Unscoped().Select("id").Where("id = ?", event.UserID).Take(&user).Error
			if err == nil {
				actorID = &user.ID
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return true, err
			}
		}

		row = database.AuditEvent{ID: rand.Text(), UserID: actorID, Username: event.Username, Action: audit.ResourceAction("server", string(event.Action)), Target: "server:" + event.ServerID, Outcome: audit.Outcome(event.State), CreatedAt: at.Unix()}
	case events.JobStateChanged:
		var outcome audit.Outcome

		switch event.Current {
		case model.JobCompleted:
			outcome = audit.Succeeded
		case model.JobCancelled:
			outcome = audit.Cancelled
		case model.JobFailed:
			outcome = audit.Failed
		default:
			return true, nil
		}

		row = database.AuditEvent{ID: rand.Text(), Action: audit.ResourceAction("job."+string(event.Type), string(event.Current)), Target: "server:" + event.SourceServerID, Outcome: outcome, CreatedAt: at.Unix()}
	case events.RequestStarted:
		row = requestAudit(event, at)
	case events.RequestFinished:
		row = requestAudit(event.RequestStarted, at)
		return true, tx.Model(&database.AuditEvent{}).Where("id = ?", row.ID).Select("UserID", "Username", "APITokenID", "Action", "Target", "Outcome", "Status").Updates(row).Error
	default:
		return false, nil
	}

	return true, tx.Create(&row).Error
}

func requestAudit(event events.RequestStarted, at time.Time) database.AuditEvent {
	return database.AuditEvent{ID: event.ID, UserID: event.UserID, Username: event.Username, APITokenID: event.APITokenID, Action: event.Action, Target: event.Target, Outcome: event.Outcome, Status: event.Status, CreatedAt: at.Unix()}
}

func requestEvent(row database.AuditEvent) events.RequestStarted {
	return events.RequestStarted{ID: row.ID, UserID: row.UserID, Username: row.Username, APITokenID: row.APITokenID, Action: row.Action, Target: row.Target, Outcome: row.Outcome, Status: row.Status}
}
