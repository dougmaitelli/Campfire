package themes

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Compile only known properties to canonical CSS values. The keys (never selectors)
// and all units are supplied by Campfire, not interpolated from the manifest.
type properties = map[string]any

func object(v any, allowed ...string) (properties, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("expected an object")
	}

	for key := range m {
		if !slices.Contains(allowed, key) {
			return nil, fmt.Errorf("unknown property %q", key)
		}
	}

	return m, nil
}

func number(v any, low, high int, unit string) (string, error) {
	n, ok := v.(float64)
	if !ok || n < float64(low) || n > float64(high) || n != float64(int(n)) {
		return "", fmt.Errorf("expected integer in [%d, %d]", low, high)
	}

	return strconv.Itoa(int(n)) + unit, nil
}

var familyName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 -]{0,47}$`)
var genericFonts = strings.Fields("serif sans-serif monospace system-ui ui-serif ui-sans-serif ui-monospace")

func compileFonts(v any, out map[string]string) error {
	m, err := object(v, "body", "heading", "headingWeight", "monospace")
	if err != nil {
		return err
	}

	for k, v := range m {
		if k == "headingWeight" {
			weight, e := number(v, 400, 800, "")
			if e != nil || !strings.HasSuffix(weight, "00") {
				return errors.New("invalid headingWeight")
			}

			out["heading-weight"] = weight

			continue
		}

		list, ok := v.([]any)
		if !ok || len(list) == 0 || len(list) > 4 {
			return fmt.Errorf("invalid %s font stack", k)
		}

		names := make([]string, 0, len(list))
		for i, item := range list {
			name, ok := item.(string)
			if !ok || !familyName.MatchString(name) || name != strings.TrimSpace(name) {
				return errors.New("invalid font family")
			}

			generic := slices.Contains(genericFonts, name)
			if i == len(list)-1 && (!generic || k == "monospace" && name != "monospace") {
				return errors.New("invalid font fallback")
			}

			if !generic {
				name = strconv.Quote(name)
			}

			names = append(names, name)
		}

		stack := strings.Join(names, ", ")
		if k == "monospace" {
			out["font-code"] = stack
			out["font-terminal"] = stack
		} else {
			out["font-"+k] = stack
		}
	}

	return nil
}

func shadow(v any) (string, error) {
	if v == "none" {
		return "none", nil
	}

	list, ok := v.([]any)
	if !ok || len(list) == 0 || len(list) > 2 {
		return "", errors.New("expected none or one to two shadow layers")
	}

	layers := make([]string, 0, len(list))
	for _, item := range list {
		m, err := object(item, "x", "y", "blur", "spread", "color", "inset")
		if err != nil {
			return "", err
		}

		var parts []string

		if inset, has := m["inset"]; has {
			b, ok := inset.(bool)
			if !ok {
				return "", errors.New("invalid inset")
			}

			if b {
				parts = append(parts, "inset")
			}
		}

		for _, p := range []struct {
			name     string
			min, max int
		}{{"x", -24, 24}, {"y", -24, 24}, {"blur", 0, 48}, {"spread", -8, 8}} {
			part, err := number(m[p.name], p.min, p.max, "px")
			if err != nil {
				return "", err
			}

			parts = append(parts, part)
		}

		c, _ := m["color"].(string)
		if !color.MatchString(c) {
			return "", errors.New("invalid shadow color")
		}

		layers = append(layers, strings.Join(append(parts, c), " "))
	}

	return strings.Join(layers, ", "), nil
}

func compileStyle(v any, interactive bool) (map[string]string, error) {
	keys := []string{"background", "border", "radius", "shadow"}
	if interactive {
		keys = append(keys, "hover", "pressed", "durationMs")
	}

	m, err := object(v, keys...)
	if err != nil {
		return nil, err
	}

	out := map[string]string{}

	for k, v := range m {
		switch k {
		case "border":
			b, e := object(v, "style", "width", "color")
			if e != nil {
				return nil, e
			}

			for key, value := range b {
				switch key {
				case "style":
					s, _ := value.(string)
					if !slices.Contains([]string{"solid", "dashed", "dotted", "none"}, s) {
						return nil, errors.New("invalid border style")
					}

					out["border-style"] = s
				case "color":
					s, _ := value.(string)
					if !color.MatchString(s) {
						return nil, errors.New("invalid border color")
					}

					out["border-color"] = s
				case "width":
					out["border-width"], err = number(value, 0, 4, "px")
					if err != nil {
						return nil, err
					}
				}
			}
		case "hover", "pressed":
			st, e := object(v, "translateY", "shadow", "background", "borderColor")
			if e != nil {
				return nil, e
			}

			for p, value := range st {
				if err := styleValue(out, k+"-", p, value); err != nil {
					return nil, err
				}
			}
		default:
			if err := styleValue(out, "", k, v); err != nil {
				return nil, err
			}
		}
	}

	return out, nil
}

func styleValue(out map[string]string, prefix, k string, v any) error {
	var (
		s   string
		err error
	)

	switch k {
	case "background":
		s, _ = v.(string)
		if !validBackground(s) {
			return errors.New("invalid background")
		}
	case "radius":
		s, err = number(v, 0, 24, "px")
	case "shadow":
		s, err = shadow(v)
	case "translateY":
		k = "offset"
		s, err = number(v, -2, 2, "px")
	case "durationMs":
		k = "duration"
		s, err = number(v, 0, 250, "ms")
	case "borderColor":
		k = "border-color"

		s, _ = v.(string)
		if !color.MatchString(s) {
			return errors.New("invalid state border color")
		}
	default:
		return fmt.Errorf("unknown style %q", k)
	}

	if err != nil {
		return err
	}

	out[prefix+k] = s

	return nil
}

func compileAppearance(data json.RawMessage, out map[string]string) error {
	var raw any

	if len(data) > maxManifestBytes {
		return errors.New("appearance too large")
	}

	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	m, err := object(raw, "roles", "components", "fonts")
	if err != nil {
		return err
	}

	if f, ok := m["fonts"]; ok {
		if err := compileFonts(f, out); err != nil {
			return err
		}
	}

	styles := map[string]map[string]string{}

	for _, group := range []string{"roles", "components"} {
		v, ok := m[group]
		if !ok {
			continue
		}

		names := []string{"control", "panel", "popup"}
		if group == "components" {
			names = []string{"button"}
		}

		items, err := object(v, names...)
		if err != nil {
			return err
		}

		for name, v := range items {
			style, err := compileStyle(v, name == "control" || name == "button")
			if err != nil {
				return fmt.Errorf("%s.%s: %w", group, name, err)
			}

			styles[name] = style
		}
	}
	// Merge individual leaves, including border and interaction properties.
	button := map[string]string{}
	maps.Copy(button, styles["control"])
	maps.Copy(button, styles["button"])

	styles["button"] = button
	for name, style := range styles {
		for k, v := range style {
			out["appearance-"+name+"-"+k] = v
		}
	}

	return nil
}
