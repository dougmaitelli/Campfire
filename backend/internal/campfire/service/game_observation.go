package service

import (
	"context"
	"time"

	"campfire/internal/campfire/gamestate"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
)

// External consumers must expire publications without relying on a browser clock.
const gamePublicationFreshFor = 60 * time.Second

type gameStateObservation struct {
	View *gamestate.View
	// UsageValidUntil is the first Unix second when the sample is stale.
	UsageValidUntil int64
}

func (o gameStateObservation) current(now int64) (*model.GameState, int64) {
	if o.View == nil || o.View.State == nil {
		return nil, 0
	}

	expires := min(o.UsageValidUntil, o.View.UpdatedAt+int64(gamePublicationFreshFor.Seconds()))
	if expires <= now {
		return nil, 0
	}

	return o.View.State, expires
}

func (s *ServerLifecycleService) observeGame(id, sparkID string, usage model.ResourceUsage, now int64) gameStateObservation {
	interval := int64(s.History.Interval.Seconds())

	view := s.monitoredGame(id, sparkID, usage, interval, now)
	if view == nil {
		return gameStateObservation{}
	}

	// Monitoring accepts age == limit. Convert that last valid second to
	// an exclusive deadline without extending the publication lifetime.
	return gameStateObservation{
		View:            &view.View,
		UsageValidUntil: now + limits.SampleFreshSeconds(interval) - usage.SampleAgeSeconds + 1,
	}
}

// cachedGameStates batches stored usage reads and applies the same placement,
// connectivity and freshness rules as monitoring. Callers also gate publication
// on current runtime availability and whether game integration is enabled.
// No Spark or integration requests are issued by this read path.
func (s *ServerLifecycleService) cachedGameStates(ctx context.Context, targets []model.ResourceTarget) ([]gameStateObservation, error) {
	result := make([]gameStateObservation, len(targets))
	if len(targets) == 0 || s.History == nil || s.gameState == nil {
		return result, nil
	}

	ids := make([]string, 0, len(targets))
	for _, target := range targets {
		ids = append(ids, target.ID)
	}

	rows, err := s.History.Store.Latest(ctx, ids)
	if err != nil {
		return nil, err
	}

	now := time.Now().Unix()

	for index, target := range targets {
		row, ok := rows[target.ID]
		if !ok || row.SparkID != target.SparkID {
			continue
		}

		usage := ageResourceUsage(row.Usage, row.ReceivedAt, now)
		result[index] = s.observeGame(target.ID, target.SparkID, usage, now)
	}

	return result, nil
}
