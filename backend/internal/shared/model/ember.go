package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"campfire/internal/shared/limits"
	"campfire/internal/shared/validation"
)

// CurrentEmberSchema is used for all newly written definitions.
const CurrentEmberSchema = 2

var envName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
var userID = regexp.MustCompile(`^[1-9][0-9]*(?::[0-9]+)?$`)
var placeholder = regexp.MustCompile(`\{\{([A-Z][A-Z0-9_]*)\}\}`)

// Variable defines a game configuration value.
type Variable struct {
	Name       string              `json:"name"`
	Default    string              `json:"default"`
	Required   bool                `json:"required"`
	Pattern    string              `json:"pattern,omitempty"`
	Editable   bool                `json:"editable"`
	Hidden     bool                `json:"hidden,omitempty"`
	Validation *VariableValidation `json:"validation,omitempty"`
}

// Installer describes how to install game server files.
type Installer struct {
	Type       string `json:"type,omitempty"`
	AppID      uint32 `json:"app_id,omitempty"`
	Platform   string `json:"platform,omitempty"`
	Image      string `json:"image,omitempty"`
	Entrypoint string `json:"entrypoint,omitempty"`
	Script     string `json:"script,omitempty"`
}

// IsSteamCMD distinguishes a native installer from legacy shell installers.
func (i *Installer) IsSteamCMD() bool { return i != nil && i.Type == "steamcmd" }

// ConfigFile describes configuration file replacements.
type ConfigFile struct {
	Path   string            `json:"path"`
	Parser ConfigParser      `json:"parser"`
	Values map[string]string `json:"values"`
	Create bool              `json:"create,omitempty"`
}

// ReadinessMatch describes a literal or RE2-compatible line matcher.
type ReadinessMatch = LogMatch

// Readiness accepts any matching marker after removing terminal escapes.
type Readiness struct {
	Any []ReadinessMatch `json:"any"`
}

// RequiredPort identifies a container port required by a game.
type RequiredPort struct {
	Primary     bool            `json:"primary,omitempty"`
	Container   int             `json:"container"`
	Protocol    NetworkProtocol `json:"protocol"`
	Description string          `json:"description,omitempty"`
}

// PortDescriptions returns display metadata keyed by container port and protocol.
func (e Ember) PortDescriptions() map[string]string {
	labels := make(map[string]string)

	for _, port := range e.RequiredPorts {
		if port.Description != "" {
			labels[fmt.Sprintf("%d/%s", port.Container, port.Protocol)] = port.Description
		}
	}

	return labels
}

// Ember is an immutable, imported native game definition.
type Ember struct {
	ID              string            `json:"id"`
	Revision        string            `json:"revision,omitempty"`
	Schema          int               `json:"schema"`
	Name            string            `json:"name"`
	Description     string            `json:"description"`
	ArtURL          string            `json:"artUrl,omitempty"`
	UpdateURL       string            `json:"updateUrl,omitempty"`
	Images          map[string]string `json:"images"`
	Startup         string            `json:"startup"`
	StartupCommands map[string]string `json:"startup_commands,omitempty"`
	StartupMode     StartupMode       `json:"startup_mode,omitempty"`
	StartupShell    string            `json:"startup_shell,omitempty"`
	WorkDir         string            `json:"work_dir"`
	User            string            `json:"user"`
	Variables       []Variable        `json:"variables"`
	Installer       *Installer        `json:"installer,omitempty"`
	ConsoleCommands *bool             `json:"console_commands,omitempty"`
	Stop            string            `json:"stop,omitempty"`
	Ready           string            `json:"ready,omitempty"`
	Readiness       *Readiness        `json:"readiness,omitempty"`
	LogAlerts       []LogAlert        `json:"log_alerts,omitempty"`
	Configs         []ConfigFile      `json:"configs,omitempty"`
	RequiredPorts   []RequiredPort    `json:"required_ports,omitempty"`
	SavedataPaths   []SavedataPath    `json:"savedata_paths,omitempty"`
	Origin          *EmberOrigin      `json:"origin,omitempty"`
}

// Normalized projects a supported older definition into the current model without
// mutating its source. Current definitions retain an intentional no-primary choice.
func (e Ember) Normalized() Ember {
	if e.Schema >= CurrentEmberSchema {
		return e
	}

	if e.Schema == 1 {
		if _, primary := e.PrimaryPort(); !primary && len(e.RequiredPorts) > 0 {
			e.RequiredPorts = slices.Clone(e.RequiredPorts)
			e.RequiredPorts[0].Primary = true
		}
	}

	e.Schema = CurrentEmberSchema

	return e
}

// SupportsConsoleCommands defaults to enabled for definitions that omit the capability.
func (e Ember) SupportsConsoleCommands() bool {
	return e.ConsoleCommands == nil || *e.ConsoleCommands
}

// EmberHash identifies definition content without storing historical copies.
func EmberHash(ember Ember) string {
	ember.ID, ember.Revision, ember.UpdateURL, ember.Origin = "", "", "", nil
	data, _ := json.Marshal(ember)
	digest := sha256.Sum256(data)

	return hex.EncodeToString(digest[:])
}

// EmberOrigin retains attribution and conversion warnings for imported Eggs.
type EmberOrigin struct {
	Format    string   `json:"format"`
	Author    string   `json:"author"`
	UpdateURL string   `json:"update_url"`
	Warnings  []string `json:"warnings"`
}

// Validate checks a native Ember definition.
func (e Ember) Validate() error {
	if e.Schema == 1 && e.ConsoleCommands != nil {
		return validation.New("ember.schema.console_version")
	}

	if err := ValidateSavedataPaths(e.SavedataPaths); err != nil {
		return err
	}

	if e.Schema < 1 || e.Schema > CurrentEmberSchema || strings.TrimSpace(e.Name) == "" || len(e.Name) > 120 {
		return validation.New("ember.schema.invalid_metadata", CurrentEmberSchema)
	}

	if err := ValidateArtURL(e.ArtURL); err != nil {
		return err
	}

	if len(e.Images) == 0 {
		return validation.New("ember.schema.missing_image")
	}

	for _, image := range e.Images {
		if err := Image(image); err != nil {
			return err
		}
	}

	seen := map[string]bool{}
	known := BuiltinEnvironment()

	for _, v := range e.Variables {
		_, builtin := known[v.Name]
		if !envName.MatchString(v.Name) || seen[v.Name] || v.Name == "STARTUP" || builtin {
			return validation.New("ember.schema.reserved_variable", v.Name)
		}

		seen[v.Name] = true
		if v.Validation != nil {
			if err := v.Validation.Validate(); err != nil {
				return validation.Failure(err, "ember.schema.variable_invalid", v.Name, err)
			}
		}

		if len(v.Pattern) > 512 {
			return validation.New("ember.schema.pattern_limit")
		}

		if v.Pattern != "" {
			if _, err := regexp.Compile(v.Pattern); err != nil {
				return validation.Failure(err, "ember.schema.variable_invalid", v.Name, err)
			}
		}
	}

	if len(e.RequiredPorts) > limits.MaxEmberPortDeclarations {
		return validation.New("ember.schema.port_limit", limits.MaxEmberPortDeclarations)
	}

	primaryCount := 0

	for _, p := range e.RequiredPorts {
		if p.Primary {
			primaryCount++
		}

		if primaryCount > 1 || (e.Schema == 1 && p.Primary) {
			return validation.New("ember.schema.primary_port")
		}

		if p.Container < limits.MinPort || p.Container > limits.MaxPort || (p.Protocol != NetworkTCP && p.Protocol != NetworkUDP) {
			return validation.New("ember.schema.invalid_port")
		}

		if len(p.Description) > 80 || strings.ContainsFunc(p.Description, unicode.IsControl) {
			return validation.New("ember.schema.port_description")
		}
	}

	for _, v := range e.Variables {
		known[v.Name] = ""
	}

	runtime := RuntimeDefinition{Startup: e.Startup, StartupMode: e.StartupMode, StartupShell: e.StartupShell, WorkDir: e.WorkDir, User: e.User, Installer: e.Installer, Stop: e.Stop, Ready: e.Ready, Readiness: e.Readiness, LogAlerts: e.LogAlerts, Configs: e.Configs}
	if err := runtime.validate(known); err != nil {
		return err
	}

	if len(e.StartupCommands) > 32 || len(e.StartupCommands) > 0 && e.Startup != "" {
		return validation.New("ember.schema.startup_mode_conflict")
	}

	for name, command := range e.StartupCommands {
		if strings.TrimSpace(name) == "" || len(name) > 120 || strings.ContainsAny(name, "\r\n\x00") || strings.TrimSpace(command) == "" {
			return validation.New("ember.schema.startup_choices_empty")
		}

		if _, err := Startup(command, known); err != nil {
			return validation.Failure(err, "ember.schema.startup_invalid", name, err)
		}
	}

	return nil
}

// ValidateArtURL accepts HTTPS artwork or an asset hosted by this panel.
func ValidateArtURL(value string) error {
	if value == "" {
		return nil
	}

	parsed, err := url.Parse(value)
	if err != nil || len(value) > 2048 || strings.ContainsFunc(value, unicode.IsSpace) || strings.ContainsFunc(value, unicode.IsControl) {
		return validation.New("ember.schema.art_url_limit")
	}

	external := parsed.Scheme == "https" && parsed.Hostname() != ""

	local := parsed.Scheme == "" && parsed.Host == "" && strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "//") && !strings.Contains(value, "\\")
	if parsed.User != nil || (!external && !local) {
		return validation.New("ember.schema.art_url")
	}

	return nil
}

// Image validates a container image reference.
func Image(s string) error {
	if s == "" || strings.HasPrefix(s, "-") || strings.ContainsAny(s, " \t\r\n\x00") {
		return validation.New("ember.schema.invalid_image")
	}

	return nil
}

// SafePath checks that a configuration path is relative and contained.
func SafePath(s string) bool {
	if s == "" || strings.HasPrefix(s, "/") || strings.ContainsAny(s, "\\\x00") {
		return false
	}

	for _, p := range strings.Split(s, "/") {
		if p == ".." {
			return false
		}
	}

	return true
}

// ResolveStartup validates a server's selection and returns its stable key and command.
func (e Ember) ResolveStartup(name string) (string, string, error) {
	if len(e.StartupCommands) == 0 {
		if name != "" {
			return "", "", validation.New("ember.schema.no_startup_choices")
		}

		return "", e.Startup, nil
	}

	if name == "" && len(e.StartupCommands) == 1 {
		for key := range e.StartupCommands {
			name = key
		}
	}

	command, ok := e.StartupCommands[name]
	if !ok {
		return "", "", validation.New("ember.schema.startup_choice")
	}

	return name, command, nil
}

// ServerStartup resolves the selected default and validates an optional server override.
func (e Ember) ServerStartup(c ServerConfiguration) (string, string, error) {
	selection, command, err := e.ResolveStartup(c.StartupCommand)
	if err != nil || c.StartupOverride == "" {
		return selection, command, err
	}

	command = c.StartupOverride
	if len(command) > 16384 || strings.TrimSpace(command) == "" || strings.ContainsRune(command, '\x00') {
		return "", "", validation.New("ember.schema.custom_startup")
	}

	known := BuiltinEnvironment()
	for _, variable := range e.Variables {
		known[variable.Name] = ""
	}

	if _, err := Startup(command, known); err != nil {
		return "", "", err
	}

	return selection, command, nil
}

// Startup validates environment placeholders in a startup command.
func Startup(s string, env map[string]string) (string, error) {
	var missing string

	out := placeholder.ReplaceAllStringFunc(s, func(m string) string {
		k := placeholder.FindStringSubmatch(m)[1]
		if _, ok := env[k]; !ok {
			missing = k
		}

		return "${" + k + "}"
	})

	if missing != "" {
		return "", validation.New("ember.schema.unknown_startup_variable", missing)
	}

	return out, nil
}
