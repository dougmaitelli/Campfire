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
		return validation.New("at most 32 log alerts are supported")
	}

	alertKeys := make(map[string]bool)

	for _, alert := range e.LogAlerts {
		if err := alert.Validate(); err != nil {
			return err
		}

		key := alert.Key()
		if alertKeys[key] {
			return validation.New("log alert matching conditions must be unique")
		}

		alertKeys[key] = true
	}

	if e.WorkDir == "" || !strings.HasPrefix(e.WorkDir, "/") || strings.ContainsAny(e.WorkDir, ",\x00\n") {
		return validation.New("work_dir must be an absolute container path")
	}

	if e.StartupMode != "" && e.StartupMode != StartupDirect && e.StartupMode != StartupImage {
		return validation.New("startup_mode must be direct or image")
	}

	if e.StartupShell != "" && e.StartupShell != "sh" && e.StartupShell != "bash" && e.StartupShell != "ash" {
		return validation.New("startup_shell must be sh, bash, or ash")
	}

	if !userID.MatchString(e.User) {
		return validation.New("runtime user must be a numeric non-root UID[:GID]")
	}

	if strings.ContainsRune(e.Startup, '\x00') {
		return validation.New("startup command must not contain null characters")
	}

	if _, err := Startup(e.Startup, known); err != nil {
		return err
	}

	if e.Installer != nil {
		if err := Image(e.Installer.Image); err != nil {
			return err
		}

		if e.Installer.Entrypoint != "bash" && e.Installer.Entrypoint != "sh" && e.Installer.Entrypoint != "ash" && e.Installer.Entrypoint != "/bin/bash" && e.Installer.Entrypoint != "/bin/sh" && e.Installer.Entrypoint != "/bin/ash" {
			return validation.New("installer entrypoint must be sh, bash, or ash")
		}
	}

	if _, err := StopSignal(e.Stop); err != nil {
		return err
	}

	for _, c := range e.Configs {
		if c.Parser != ConfigParserProperties && c.Parser != ConfigParserJSON && c.Parser != ConfigParserYAML && c.Parser != ConfigParserINI && c.Parser != ConfigParserFile {
			return validation.New("unsupported config parser %q", c.Parser)
		}

		if !SafePath(c.Path) {
			return validation.New("config path must be relative and contained")
		}

		for k, v := range c.Values {
			if err := ConfigKey(c.Parser, k); err != nil {
				return err
			}

			if c.Parser == ConfigParserProperties && (strings.ContainsAny(k, "=\r\n") || strings.ContainsAny(v, "\r\n")) {
				return validation.New("invalid properties replacement")
			}

			if (c.Parser == ConfigParserINI || c.Parser == ConfigParserFile) && strings.ContainsAny(v, "\r\n\x00") {
				return validation.New("INI and file replacements must be single lines")
			}
		}
	}

	stop, err := Startup(e.Stop, known)
	if err != nil {
		return err
	}

	if strings.Contains(stop, "{{") || strings.Contains(stop, "}}") {
		return validation.New("malformed stop command placeholder")
	}

	if len(e.Stop) > 1024 || strings.ContainsAny(e.Stop, "\r\n\x00") {
		return validation.New("stop command must be a single line of at most 1024 bytes")
	}

	if e.Readiness != nil {
		if e.Ready != "" || len(e.Readiness.Any) == 0 || len(e.Readiness.Any) > 16 {
			return validation.New("use ready or 1–16 readiness matchers")
		}

		for _, match := range e.Readiness.Any {
			if len(match.Value) == 0 || len(match.Value) > 512 || strings.Contains(match.Value, "{{") {
				return validation.New("readiness matchers require 1–512 bytes without placeholders")
			}

			if match.Regex {
				if _, err := regexp.Compile(match.Value); err != nil {
					return validation.Failure(err, "invalid readiness regex: %v", err)
				}
			}
		}
	}

	return nil
}
