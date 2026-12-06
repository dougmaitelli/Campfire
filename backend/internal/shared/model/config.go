package model

import (
	"strings"
	"unicode"

	"campfire/internal/shared/validation"
)

// ConfigParser identifies a supported game configuration file format.
type ConfigParser string

// Configuration parsers define how replacement keys and values are interpreted.
const (
	ConfigParserProperties ConfigParser = "properties"
	ConfigParserJSON       ConfigParser = "json"
	ConfigParserYAML       ConfigParser = "yaml"
	ConfigParserINI        ConfigParser = "ini"
	ConfigParserFile       ConfigParser = "file"
)

// ConfigKey validates the supported parser-specific path syntax before dispatch.
func ConfigKey(parser ConfigParser, key string) error {
	if key == "" || len(key) > 1024 || strings.ContainsFunc(key, unicode.IsControl) {
		return validation.New("config.path.replacement_key")
	}

	if parser == ConfigParserJSON || parser == ConfigParserYAML {
		parts := strings.Split(key, ".")
		if len(parts) > 32 {
			return validation.New("config.path.depth")
		}

		for _, part := range parts {
			if part == "" || strings.ContainsAny(part, "[]") || strings.Contains(part, "*") && part != "*" {
				return validation.New("config.path.syntax")
			}
		}
	}

	if parser == ConfigParserINI {
		if _, _, err := INIKey(key); err != nil {
			return err
		}
	}

	return nil
}

// INIKey supports section.key and [section.with.dots].key selectors.
func INIKey(key string) (string, string, error) {
	section, name, found := strings.Cut(key, ".")
	if strings.HasPrefix(key, "[") {
		end := strings.Index(key, "].")
		if end < 2 {
			return "", "", validation.New("config.path.ini_section")
		}

		section, name, found = key[1:end], key[end+2:], true
	}

	if !found {
		section, name = "", key
	}

	if name == "" || strings.ContainsAny(section, "[]\r\n") || strings.ContainsAny(name, "[]=\r\n") {
		return "", "", validation.New("config.path.ini_key")
	}

	return section, name, nil
}
