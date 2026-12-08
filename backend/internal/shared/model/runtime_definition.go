package model

import (
	"regexp"
	"strings"

	"campfire/internal/shared/validation"
)

// StartupMode selects which program interprets the startup template.
type StartupMode string

// Supported startup modes; omission retains direct execution.
const (
	StartupDirect StartupMode = "direct"
	StartupImage  StartupMode = "image"
)

// validate is shared with Ember authoring validation so both boundaries enforce
// the same container, configuration-file, and command safety constraints.
func (e RuntimeDefinition) validate(known map[string]string) error {
	if len(e.LogAlerts) > 32 {
		return validation.New("runtime.config.alert_limit")
	}

	alertKeys := make(map[string]bool)

	for _, alert := range e.LogAlerts {
		if err := alert.Validate(); err != nil {
			return err
		}

		key := alert.Key()
		if alertKeys[key] {
			return validation.New("runtime.config.duplicate_condition")
		}

		alertKeys[key] = true
	}

	if e.WorkDir == "" || !strings.HasPrefix(e.WorkDir, "/") || strings.ContainsAny(e.WorkDir, ",\x00\n") {
		return validation.New("runtime.config.work_dir")
	}

	if e.StartupMode != "" && e.StartupMode != StartupDirect && e.StartupMode != StartupImage {
		return validation.New("runtime.config.startup_mode")
	}

	if e.StartupShell != "" && e.StartupShell != "sh" && e.StartupShell != "bash" && e.StartupShell != "ash" {
		return validation.New("runtime.config.startup_shell")
	}

	if !userID.MatchString(e.User) {
		return validation.New("runtime.config.user")
	}

	if strings.ContainsRune(e.Startup, '\x00') {
		return validation.New("runtime.config.startup_null")
	}

	if _, err := Startup(e.Startup, known); err != nil {
		return err
	}

	if e.Installer != nil {
		if err := e.Installer.validate(); err != nil {
			return err
		}
	}

	if _, err := StopSignal(e.Stop); err != nil {
		return err
	}

	for _, c := range e.Configs {
		if c.Parser != ConfigParserProperties && c.Parser != ConfigParserJSON && c.Parser != ConfigParserYAML && c.Parser != ConfigParserINI && c.Parser != ConfigParserFile {
			return validation.New("runtime.config.parser", c.Parser)
		}

		if !SafePath(c.Path) {
			return validation.New("runtime.config.path_scope")
		}

		for k, v := range c.Values {
			if err := ConfigKey(c.Parser, k); err != nil {
				return err
			}

			if c.Parser == ConfigParserJSON || c.Parser == ConfigParserYAML {
				if _, _, err := ResolveConfigString(k, v, known); err != nil {
					return err
				}
			}

			if c.Parser == ConfigParserProperties && (strings.ContainsAny(k, "=\r\n") || strings.ContainsAny(v, "\r\n")) {
				return validation.New("runtime.config.properties_replacement")
			}

			if (c.Parser == ConfigParserINI || c.Parser == ConfigParserFile) && strings.ContainsAny(v, "\r\n\x00") {
				return validation.New("runtime.config.multiline_replacement")
			}
		}
	}

	stop, err := Startup(e.Stop, known)
	if err != nil {
		return err
	}

	if strings.Contains(stop, "{{") || strings.Contains(stop, "}}") {
		return validation.New("runtime.config.stop_placeholder")
	}

	if len(e.Stop) > 1024 || strings.ContainsAny(e.Stop, "\r\n\x00") {
		return validation.New("runtime.config.stop_line")
	}

	if e.Readiness != nil {
		if e.Ready != "" || len(e.Readiness.Any) == 0 || len(e.Readiness.Any) > 16 {
			return validation.New("runtime.config.readiness_count")
		}

		for _, match := range e.Readiness.Any {
			if len(match.Value) == 0 || len(match.Value) > 512 || strings.Contains(match.Value, "{{") {
				return validation.New("runtime.config.readiness_marker")
			}

			if match.Regex {
				if _, err := regexp.Compile(match.Value); err != nil {
					return validation.Failure(err, "runtime.config.readiness_regex", err)
				}
			}
		}
	}

	return nil
}
