package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"campfire/internal/campfire/service"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/settings"
)

func (opts *runtimeOptions) notificationConfig() (service.AlertConfig, service.AppriseConfig, error) {
	var config service.AlertConfig
	for _, item := range []struct {
		raw    string
		name   string
		target *float64
	}{
		{*opts.alertCPUPercent, settings.CampfireAlertCPUPercent.EnvironmentName, &config.CPUPercent},
		{*opts.alertMemoryPercent, settings.CampfireAlertMemoryPercent.EnvironmentName, &config.MemoryPercent},
		{*opts.alertDiskPercent, settings.CampfireAlertDiskPercent.EnvironmentName, &config.DiskPercent},
	} {
		value, err := strconv.ParseFloat(item.raw, 64)
		if err != nil {
			return config, service.AppriseConfig{}, fmt.Errorf("%s must be a percentage", item.name)
		}

		*item.target = value
	}

	duration, err := strconv.ParseInt(*opts.alertDurationSeconds, 10, 64)
	if err != nil || duration < 0 || duration > int64(limits.MaxAlertDuration/time.Second) {
		return config, service.AppriseConfig{}, fmt.Errorf("%s is outside its supported range", settings.CampfireAlertDurationSeconds.EnvironmentName)
	}

	config.Duration = time.Duration(duration) * time.Second

	health, err := strconv.ParseBool(opts.alertHealthEnabled.String())
	if err != nil {
		return config, service.AppriseConfig{}, fmt.Errorf("%s must be a boolean", settings.CampfireAlertHealthEnabled.EnvironmentName)
	}

	config.Health = health
	if err := config.Validate(); err != nil {
		return config, service.AppriseConfig{}, err
	}

	split := func(raw string) []string {
		items := make([]string, 0)

		for _, value := range strings.Split(raw, ",") {
			if value = strings.TrimSpace(value); value != "" {
				items = append(items, value)
			}
		}

		return items
	}
	apprise := service.AppriseConfig{
		URL:  *opts.appriseURL,
		URLs: split(*opts.appriseURLs),
		Tags: split(*opts.appriseTags),
	}

	return config, apprise, apprise.Validate()
}
