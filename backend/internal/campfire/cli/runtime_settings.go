package cli

import (
	"flag"
	"fmt"
	"strconv"
	"time"

	"campfire/internal/campfire/backupstorage"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/cliutil"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/settings"
)

type runtimeOptions struct {
	resourceIntervalSeconds, resourceRetentionDays        *string
	alertCPUPercent, alertMemoryPercent, alertDiskPercent *string
	alertDurationSeconds                                  *string
	alertHealthEnabled                                    *booleanSetting
	appriseURL, appriseURLs, appriseTags                  *string
	s3Bucket, s3Region, s3Endpoint, s3Prefix              *string
	s3PathStyle                                           *booleanSetting
}

func registerRuntimeSettings(flags *flag.FlagSet) *runtimeOptions {
	defaults := service.DefaultAlertConfig()

	return &runtimeOptions{
		resourceIntervalSeconds: settings.CampfireResourceIntervalSeconds.String(flags, strconv.FormatInt(int64(service.DefaultResourceInterval/time.Second), 10), "resource collection interval in seconds, 1–300"),
		resourceRetentionDays:   settings.CampfireResourceRetentionDays.String(flags, strconv.FormatInt(int64(service.DefaultResourceRetention/limits.Day), 10), "resource history retention in days, 1–365"),
		alertCPUPercent:         settings.CampfireAlertCPUPercent.String(flags, strconv.FormatFloat(defaults.CPUPercent, 'g', -1, 64), "CPU alert percentage; 0 disables"),
		alertMemoryPercent:      settings.CampfireAlertMemoryPercent.String(flags, strconv.FormatFloat(defaults.MemoryPercent, 'g', -1, 64), "memory alert percentage; 0 disables"),
		alertDiskPercent:        settings.CampfireAlertDiskPercent.String(flags, strconv.FormatFloat(defaults.DiskPercent, 'g', -1, 64), "disk alert percentage; 0 disables"),
		alertDurationSeconds:    settings.CampfireAlertDurationSeconds.String(flags, strconv.FormatInt(int64(defaults.Duration/time.Second), 10), "alert and recovery persistence in seconds, 0–86400"),
		alertHealthEnabled:      registerRuntimeBool(flags, settings.CampfireAlertHealthEnabled, defaults.Health, "enable Spark and server health alerts"),
		appriseURL:              settings.CampfireAppriseURL.String(flags, "", "complete Apprise notify endpoint"),
		appriseURLs:             settings.CampfireAppriseURLs.String(flags, "", "comma-separated Apprise target URLs"),
		appriseTags:             settings.CampfireAppriseTags.String(flags, "", "comma-separated Apprise routing tags"),
		s3Bucket:                settings.CampfireS3Bucket.String(flags, "", "S3 backup bucket"),
		s3Region:                settings.CampfireS3Region.String(flags, "us-east-1", "S3 region"),
		s3Endpoint:              settings.CampfireS3Endpoint.String(flags, "", "S3-compatible service endpoint"),
		s3Prefix:                settings.CampfireS3Prefix.String(flags, "", "S3 backup object-key prefix"),
		s3PathStyle:             registerRuntimeBool(flags, settings.CampfireS3PathStyle, false, "use path-style S3 addressing"),
	}
}

func registerRuntimeBool(flags *flag.FlagSet, setting cliutil.Setting, fallback bool, usage string) *booleanSetting {
	value := booleanSetting(setting.Value(strconv.FormatBool(fallback)))
	flags.Var(&value, setting.FlagName, usage+" ("+setting.EnvironmentName+")")

	return &value
}

// Validate environment booleans after parsing so an explicit flag can override
// an invalid environment value, just as it can for numeric and string settings.
type booleanSetting string

func (value *booleanSetting) String() string { return string(*value) }

func (value *booleanSetting) IsBoolFlag() bool { return true }

func (value *booleanSetting) Set(raw string) error {
	if _, err := strconv.ParseBool(raw); err != nil {
		return err
	}

	*value = booleanSetting(raw)

	return nil
}

func (opts *runtimeOptions) backupStorageConfig() (backupstorage.Config, error) {
	pathStyle, err := strconv.ParseBool(opts.s3PathStyle.String())
	if err != nil {
		return backupstorage.Config{}, fmt.Errorf("%s must be a boolean", settings.CampfireS3PathStyle.EnvironmentName)
	}

	return backupstorage.Config{
		Bucket:    *opts.s3Bucket,
		Region:    *opts.s3Region,
		Endpoint:  *opts.s3Endpoint,
		Prefix:    *opts.s3Prefix,
		PathStyle: pathStyle,
	}, nil
}
