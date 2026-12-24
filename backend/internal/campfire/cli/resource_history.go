package cli

import (
	"fmt"
	"strconv"
	"time"

	"campfire/internal/shared/limits"
	"campfire/internal/shared/settings"
)

func (opts *runtimeOptions) resourceHistoryConfig() (time.Duration, time.Duration, error) {
	interval, err := strconv.ParseInt(*opts.resourceIntervalSeconds, 10, 64)
	if err != nil || interval < 1 || interval > 300 {
		return 0, 0, fmt.Errorf("%s must be between 1 and 300", settings.CampfireResourceIntervalSeconds.EnvironmentName)
	}

	retention, err := strconv.ParseInt(*opts.resourceRetentionDays, 10, 64)
	if err != nil || retention < 1 || retention > limits.MaxResourceRetentionDays {
		return 0, 0, fmt.Errorf("%s must be between 1 and 365", settings.CampfireResourceRetentionDays.EnvironmentName)
	}

	return time.Duration(interval) * time.Second, time.Duration(retention) * limits.Day, nil
}
