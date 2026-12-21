package service

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/limits"
)

// HistoryRetention holds independent age limits. Zero disables pruning by age.
// Configure it before starting ActivityService.
type HistoryRetention struct {
	AuditDays        int
	OperationDays    int
	NotificationDays int
}

// Validate rejects negative ages and bounds duration arithmetic to 100 years.
func (r HistoryRetention) Validate() error {
	for _, days := range [...]int{r.AuditDays, r.OperationDays, r.NotificationDays} {
		if days < 0 || days > limits.BackupRetentionDays {
			return errors.New("history retention days must be between 0 and 36500 (0 keeps records forever)")
		}
	}

	return nil
}

// NotificationAge is the shared age limit for inbox and external delivery history.
func (r HistoryRetention) NotificationAge() time.Duration {
	return time.Duration(r.NotificationDays) * limits.Day
}

func (s *ActivityService) pruneHistory(ctx context.Context, now time.Time) (bool, error) {
	cutoff := func(age time.Duration) time.Time {
		if age == 0 {
			return time.Time{}
		}

		return now.Add(-age)
	}

	return s.Store.PruneHistory(ctx, repository.HistoryCutoffs{
		Audit:            cutoff(time.Duration(s.Retention.AuditDays) * limits.Day),
		Operations:       cutoff(time.Duration(s.Retention.OperationDays) * limits.Day),
		Notifications:    cutoff(s.Retention.NotificationAge()),
		PluginReceiptsAt: now,
	})
}

func (s *ActivityService) maintainHistory(ctx context.Context) {
	defer s.wg.Done()

	timer := time.NewTimer(0)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			batchCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			more, err := s.pruneHistory(batchCtx, time.Now())

			cancel()

			if err != nil && ctx.Err() == nil {
				slog.Error("prune activity history", "error", err)
			}

			interval := time.Hour
			if more && err == nil {
				interval = time.Second
			}

			timer.Reset(interval)
		}
	}
}
