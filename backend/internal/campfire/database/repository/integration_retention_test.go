package repository_test

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	core "campfire/internal/campfire/integrations"
	"campfire/internal/campfire/notification"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/serverevents"
	"campfire/internal/shared/limits"
)

func TestIntegrationRetentionPreservesWorkAndDeduplication(t *testing.T) {
	db, store, _ := integrationStore(t)
	now := time.Now()

	states := []notification.DeliveryState{notification.DeliveryDelivered, notification.DeliveryFailed, core.MessageUnverified, notification.DeliveryPending, core.MessageUncertain, core.MessageCredentialsBlocked, core.MessageDestinationBlocked, core.CardReady, core.MessageRateLimited}
	for index, state := range states {
		category := serverevents.GameEvents
		if state == core.CardReady || state == core.MessageRateLimited {
			category = core.CardCategory
		}

		row := database.IntegrationMessage{BindingID: "binding", EventID: "retention-" + strconv.Itoa(index), Category: category, DestinationID: "channel", Payload: json.RawMessage(`{"private":"data"}`), State: state, Error: "old error", CreatedAt: now.Add(-40 * limits.Day).Unix()}
		if err := db.ORM().Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := store.PruneMessageHistory(t.Context(), now, 7*limits.Day); err != nil {
		t.Fatal(err)
	}

	var rows []database.IntegrationMessage
	if err := db.ORM().Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}

	for index, row := range rows {
		if row.Category != core.CardCategory {
			if row.State != core.MessageReceipt || string(row.Payload) != "{}" || row.Error != "" {
				t.Fatal("history was not compacted", row)
			}
		} else if row.State != states[index] || string(row.Payload) == "{}" {
			t.Fatal("live work was pruned", row)
		}
	}

	replay, err := store.EnqueueMessage(t.Context(), "binding", "retention-0", serverevents.GameEvents, json.RawMessage(`{}`), now)
	if err != nil || replay.ID != rows[0].ID || replay.State != core.MessageReceipt {
		t.Fatal("receipt allowed replay", replay, err)
	}

	history, err := store.MessageStatusPage(t.Context(), "binding", []serverevents.Category{serverevents.GameEvents}, "", pagination.Request{Page: 1, Size: pagination.DefaultSize})
	if err != nil || history.Pagination.TotalItems != 0 || len(history.Items) != 0 {
		t.Fatal("receipts appeared in history", history, err)
	}

	if err := store.PruneMessageHistory(t.Context(), now.Add(51*limits.Day), 0); err != nil {
		t.Fatal(err)
	}

	var receipts int64
	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("state = ?", core.MessageReceipt).Count(&receipts).Error; err != nil || receipts != 0 {
		t.Fatal("expired receipts retained", receipts, err)
	}
}

func TestIntegrationRetentionUsesConfiguredAge(t *testing.T) {
	db, store, _ := integrationStore(t)
	now := time.Now().Truncate(time.Second)

	const week = 7 * limits.Day

	for _, age := range []time.Duration{week, week + time.Second, 6 * week} {
		row := database.IntegrationMessage{
			BindingID: "binding", EventID: age.String(), Category: serverevents.GameEvents,
			DestinationID: "channel", Payload: json.RawMessage(`{"body":"message"}`),
			State: notification.DeliveryFailed, CreatedAt: now.Add(-age).Unix(),
		}
		if err := db.ORM().Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}

	check := func(age time.Duration, want int64) {
		t.Helper()

		if err := store.PruneMessageHistory(t.Context(), now, age); err != nil {
			t.Fatal(err)
		}

		var count int64
		if err := db.ORM().Model(&database.IntegrationMessage{}).Where("state = ?", notification.DeliveryFailed).Count(&count).Error; err != nil || count != want {
			t.Fatal("wrong history size for retention", age, count, err)
		}
	}

	check(0, 3)
	check(8*week, 3)
	check(week, 1)

	var remaining database.IntegrationMessage
	if err := db.ORM().Where("state = ?", notification.DeliveryFailed).Take(&remaining).Error; err != nil || remaining.EventID != week.String() {
		t.Fatal("message at the age cutoff should still be visible", remaining, err)
	}
}

func TestIntegrationRetentionBoundsHistoryWithEqualTimestamps(t *testing.T) {
	db, store, _ := integrationStore(t)
	now := time.Now()

	rows := make([]database.IntegrationMessage, 10002)
	for i := range rows {
		rows[i] = database.IntegrationMessage{BindingID: "binding", EventID: "limit-" + strconv.Itoa(i), Category: serverevents.GameEvents, DestinationID: "channel", Payload: json.RawMessage(`{}`), State: notification.DeliveryDelivered, CreatedAt: now.Unix()}
	}

	if err := db.ORM().CreateInBatches(rows, 500).Error; err != nil {
		t.Fatal(err)
	}

	if err := store.PruneMessageHistory(t.Context(), now, 0); err != nil {
		t.Fatal(err)
	}

	var live, receipts int64
	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("state = ?", notification.DeliveryDelivered).Count(&live).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("state = ?", core.MessageReceipt).Count(&receipts).Error; err != nil {
		t.Fatal(err)
	}

	if live != 10000 || receipts != 2 {
		t.Fatal("history count was not bounded", live, receipts)
	}
}
