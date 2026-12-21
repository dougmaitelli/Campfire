package repository

import (
	"crypto/rand"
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

func (*EventPublisher) auditEvent(tx *gorm.DB, pub *publication) (bool, error) {
	var row database.AuditEvent

	switch event := pub.source.(type) {
	case events.SparkPortsAllocated:
		bindings := make([]string, 0, len(event.Added))
		for _, a := range event.Added {
			bindings = append(bindings, net.JoinHostPort(a.BindIP, strconv.Itoa(a.Start))+"/"+string(a.Protocol))
		}

		row = database.AuditEvent{ID: rand.Text(), UserID: &event.UserID, Username: event.Username, APITokenID: event.APITokenID, Action: audit.ResourceAction("spark", "ports.allocate"), Target: "spark:" + event.SparkID + " server:" + event.ServerID + " " + strings.Join(bindings, ", "), Outcome: audit.Succeeded, CreatedAt: pub.at.Unix()}
	case events.OperationFinished:
		return true, auditOperations(tx, []events.OperationFinished{event}, pub.at.Unix())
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

		row = database.AuditEvent{ID: rand.Text(), Action: audit.ResourceAction("job."+string(event.Type), string(event.Current)), Target: "server:" + event.SourceServerID, Outcome: outcome, CreatedAt: pub.at.Unix()}
	case events.RequestStarted:
		row = requestAudit(event, pub.at)
	case events.RequestFinished:
		row = requestAudit(event.RequestStarted, pub.at)
		return true, tx.Model(&database.AuditEvent{}).Where("id = ?", row.ID).Select("UserID", "Username", "APITokenID", "Action", "Target", "Outcome", "Status").Updates(row).Error
	default:
		return false, nil
	}

	return true, tx.Create(&row).Error
}

// Execution history retains the original username even if its actor is gone.
// Soft-deleted accounts still have a valid audit foreign key.
func auditOperations(tx *gorm.DB, finished []events.OperationFinished, now int64) error {
	actors := make(map[int64]*int64)

	var ids []int64

	for i := range finished {
		id := finished[i].UserID
		if _, seen := actors[id]; id != 0 && !seen {
			actors[id] = nil
			ids = append(ids, id)
		}
	}

	if len(ids) != 0 {
		var present []int64
		if err := tx.Unscoped().Model(&database.User{}).Where("id IN ?", ids).Pluck("id", &present).Error; err != nil {
			return err
		}

		for i := range present {
			actors[present[i]] = &present[i]
		}
	}

	rows := make([]database.AuditEvent, len(finished))
	for i, event := range finished {
		rows[i] = database.AuditEvent{
			ID: rand.Text(), UserID: actors[event.UserID], Username: event.Username,
			Action: audit.ResourceAction("server", string(event.Action)), Target: "server:" + event.ServerID,
			Outcome: audit.Outcome(event.State), CreatedAt: now,
		}
		if event.PluginID != "" && event.Action != database.ScheduleActionPlugin {
			rows[i].PluginID = event.PluginID
			rows[i].OperationID = event.OperationID
		}
	}

	return tx.Create(&rows).Error
}

func requestAudit(event events.RequestStarted, at time.Time) database.AuditEvent {
	return database.AuditEvent{ID: event.ID, UserID: event.UserID, Username: event.Username, APITokenID: event.APITokenID, Action: event.Action, Target: event.Target, Outcome: event.Outcome, Status: event.Status, CreatedAt: at.Unix()}
}

func requestEvent(row database.AuditEvent) events.RequestStarted {
	return events.RequestStarted{ID: row.ID, UserID: row.UserID, Username: row.Username, APITokenID: row.APITokenID, Action: row.Action, Target: row.Target, Outcome: row.Outcome, Status: row.Status}
}
