package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"campfire/internal/shared/model"
	"campfire/internal/shared/validation"
)

// eggList accepts PHP's empty-object representation of an empty exported list.
// Nonempty lists still use the strict decoder, including their nested fields.
type eggList[T any] []T

func (list *eggList[T]) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("{}")) {
		*list = nil
		return nil
	}

	return strictDefinition(data, (*[]T)(list))
}

type eggDefinition struct {
	SavedataPaths []model.SavedataPath `json:"savedata_paths,omitempty"`
	Comment       json.RawMessage      `json:"_comment"`
	Meta          struct {
		Version   string `json:"version"`
		UpdateURL string `json:"update_url"`
	} `json:"meta"`
	ExportedAt      string            `json:"exported_at"`
	Name            string            `json:"name"`
	Author          string            `json:"author"`
	UUID            string            `json:"uuid"`
	Description     string            `json:"description"`
	Icon            string            `json:"icon"`
	Tags            eggList[string]   `json:"tags"`
	Features        eggList[string]   `json:"features"`
	DockerImages    map[string]string `json:"docker_images"`
	Images          eggList[string]   `json:"images"`
	Image           string            `json:"image"`
	FileDenylist    json.RawMessage   `json:"file_denylist"`
	Startup         string            `json:"startup"`
	StartupCommands map[string]string `json:"startup_commands"`
	Config          struct {
		Files   json.RawMessage `json:"files"`
		Startup json.RawMessage `json:"startup"`
		Logs    json.RawMessage `json:"logs"`
		Stop    string          `json:"stop"`
	} `json:"config"`
	Scripts struct {
		Installation *struct {
			Script     *string `json:"script"`
			Container  string  `json:"container"`
			Entrypoint string  `json:"entrypoint"`
		} `json:"installation"`
	} `json:"scripts"`
	Variables          eggList[eggVariable] `json:"variables"`
	ConfigFrom         json.RawMessage      `json:"config_from"`
	CopyScriptFrom     json.RawMessage      `json:"copy_script_from"`
	ScriptIsPrivileged bool                 `json:"script_is_privileged"`
	ForceOutgoingIP    bool                 `json:"force_outgoing_ip"`
	Mounts             json.RawMessage      `json:"mounts"`
}

type eggVariable struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Environment string          `json:"env_variable"`
	Default     json.RawMessage `json:"default_value"`
	Viewable    *bool           `json:"user_viewable"`
	Editable    bool            `json:"user_editable"`
	Rules       json.RawMessage `json:"rules"`
	FieldType   json.RawMessage `json:"field_type"`
	Sort        int             `json:"sort"`
}

func convertEgg(data []byte, report *EmberPreview) model.Ember {
	var egg eggDefinition
	if err := strictDefinition(data, &egg); err != nil {
		report.fail("definition", err)
		return model.Ember{}
	}

	ember := model.Ember{Schema: 1, Name: egg.Name, Description: egg.Description, Images: egg.DockerImages, WorkDir: "/home/container", User: "1000:1000", Variables: []model.Variable{}, Stop: egg.Config.Stop, Origin: &model.EmberOrigin{Format: egg.Meta.Version, Author: egg.Author, UpdateURL: egg.Meta.UpdateURL, Warnings: []string{}}}
	ember.SavedataPaths = egg.SavedataPaths

	if egg.Meta.Version == "PTDL_v1" {
		if len(egg.DockerImages) > 0 {
			report.fail("docker_images", validation.New("egg.image_field"))
		}

		ember.Images = map[string]string{}
		for _, image := range egg.Images {
			ember.Images[image] = image
		}

		if egg.Image != "" {
			ember.Images[egg.Image] = egg.Image
		}
	} else if len(egg.Images) > 0 {
		report.fail("images", validation.New("egg.images_required"))
	}

	if egg.Meta.Version != "PTDL_v1" && egg.Image != "" {
		report.warn("image", validation.New("egg.legacy_image"))
	}

	if egg.Meta.Version == "PLCN_v3" {
		ember.StartupCommands = egg.StartupCommands
		if len(ember.StartupCommands) == 0 {
			report.fail("startup_commands", validation.New("egg.startup_required"))
		}

		if egg.Startup != "" {
			report.fail("startup", validation.New("egg.startup_field"))
		}
	} else {
		ember.Startup = egg.Startup
		if len(egg.StartupCommands) > 0 {
			report.fail("startup_commands", validation.New("egg.named_startup_version"))
		}
	}

	if !emptyEggValue(egg.FileDenylist) {
		report.fail("file_denylist", validation.New("egg.file_denylist"))
	}

	if !emptyEggValue(egg.Mounts) {
		report.fail("mounts", validation.New("egg.external_mounts"))
	}

	for field, raw := range map[string]json.RawMessage{"config_from": egg.ConfigFrom, "copy_script_from": egg.CopyScriptFrom} {
		if !emptyEggValue(raw) && string(raw) != "0" {
			report.fail(field, validation.New("egg.inherited_settings"))
		}
	}

	if egg.ScriptIsPrivileged {
		report.fail("script_is_privileged", validation.New("egg.privileged_installer"))
	}

	if egg.ForceOutgoingIP {
		report.fail("force_outgoing_ip", validation.New("egg.outgoing_address"))
	}

	for _, feature := range egg.Features {
		if rule, ok := eggFeatureLogAlert(feature); ok {
			duplicate := false
			for _, existing := range ember.LogAlerts {
				duplicate = duplicate || existing.Key() == rule.Key()
			}

			if !duplicate {
				ember.LogAlerts = append(ember.LogAlerts, rule)
			}
		}

		switch feature {
		case "eula":
			report.warn("features.eula", validation.New("egg.minecraft_eula"))
		case "java_version":
			report.warn("features.java_version", validation.New("egg.java_selection"))
		case "pid_limit":
			report.note("features.pid_limit", validation.New("egg.process_limits"))
		case "steam_disk_space":
			report.warn("features.steam_disk_space", validation.New("egg.steam_disk_check"))
		default:
			report.fail("features", validation.New("egg.feature_unknown", feature))
		}
	}

	for index, variable := range egg.Variables {
		path := fmt.Sprintf("variables[%d]", index)

		value, err := eggScalar(variable.Default)
		if err != nil {
			report.fail(path+".default_value", validation.New("egg.variable_default_type"))
		}

		converted, err := convertEggRules(variable.Rules)
		if err != nil {
			report.fail(path+".rules", err)
		}

		converted.Name = variable.Environment
		converted.Default = value

		converted.Editable = variable.Editable

		converted.Hidden = variable.Viewable == nil || !*variable.Viewable
		if !converted.Editable {
			report.warn(path+".user_editable", validation.New("egg.pinned_variables"))
		}

		if converted.Pattern != "" {
			report.note(path+".rules", validation.New("egg.regex_engine"))
		}

		if converted.Validation != nil && converted.Validation.Format == model.VariableFormatURL {
			report.note(path+".rules", validation.New("egg.url_validation"))
		}

		if converted.Default != "" && converted.ValidateValue(converted.Default) != nil {
			report.fail(path+".default_value", validation.New("egg.default_invalid"))
		}

		if converted.Default == "" && converted.Required && !converted.Editable {
			report.fail(path+".default_value", validation.New("egg.variable_default_required"))
		}

		ember.Variables = append(ember.Variables, converted)
	}

	if install := egg.Scripts.Installation; install != nil && install.Script != nil && strings.TrimSpace(*install.Script) != "" {
		ember.Installer = &model.Installer{Image: install.Container, Entrypoint: install.Entrypoint, Script: *install.Script}
		if strings.Contains(*install.Script, "{{") {
			report.fail("scripts.installation.script", validation.New("egg.install_placeholders"))
		}
	}

	ember.Startup = eggTemplate(ember.Startup, ember.Variables, "startup", report)
	for name, command := range ember.StartupCommands {
		ember.StartupCommands[name] = eggTemplate(command, ember.Variables, "startup_commands."+name, report)
	}

	ember.StartupMode = model.StartupImage
	ember.StartupShell = "bash" // fallback if the operator chooses direct mode

	ember.Stop = eggTemplate(ember.Stop, ember.Variables, "config.stop", report)

	convertEggProcess(egg.Config.Startup, egg.Config.Logs, &ember, report)
	ember.Configs = convertEggFiles(egg.Config.Files, ember.Variables, report)
	report.note("runtime", validation.New("egg.runtime_contract"))
	report.warn("ports", validation.New("egg.port_mapping"))

	for _, issue := range report.Warnings {
		ember.Origin.Warnings = append(ember.Origin.Warnings, issue.Field+": "+issue.Message)
	}

	return ember
}

func emptyEggValue(raw json.RawMessage) bool {
	value := strings.TrimSpace(string(raw))
	return value == "" || value == "null" || value == "[]" || value == "{}" || value == `""`
}

func eggScalar(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", nil
	}

	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text, nil
	}

	if bytes.Equal(raw, []byte("true")) || bytes.Equal(raw, []byte("false")) {
		return string(raw), nil
	}

	var number json.Number
	if err := json.Unmarshal(raw, &number); err == nil {
		return number.String(), nil
	}

	return "", validation.New("egg.scalar_expected")
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}

	sort.Strings(keys)

	return keys
}

// eggObject accepts nested JSON strings used by both panels and objects used by YAML exports.
func eggObject(raw json.RawMessage, target any) error {
	if emptyEggValue(raw) {
		raw = []byte("{}")
	}

	if len(raw) > 0 && raw[0] == '"' {
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return err
		}

		if strings.TrimSpace(text) == "" {
			text = "{}"
		}

		normalized, err := definitionDocument([]byte(text))
		if err != nil {
			return err
		}

		raw = normalized
	}

	return strictDefinition(raw, target)
}

func convertEggProcess(startup, logs json.RawMessage, ember *model.Ember, report *EmberPreview) {
	var process struct {
		// Accept the Egg option; native console matching always strips colors.
		StripANSI       bool              `json:"strip_ansi"`
		Done            json.RawMessage   `json:"done"`
		UserInteraction []json.RawMessage `json:"userInteraction"`
	}
	if err := eggObject(startup, &process); err != nil {
		report.fail("config.startup", validation.New("egg.startup_detection"))
	} else {
		var done []string

		if !emptyEggValue(process.Done) {
			var literal string
			if err := json.Unmarshal(process.Done, &literal); err == nil {
				if literal != "" {
					done = []string{literal}
				}
			} else if err := json.Unmarshal(process.Done, &done); err != nil {
				report.fail("config.startup.done", validation.New("egg.readiness_type"))
			}
		}

		if len(process.UserInteraction) > 0 {
			for _, raw := range process.UserInteraction {
				var marker string
				if err := json.Unmarshal(raw, &marker); err != nil {
					report.fail("config.startup.userInteraction", validation.New("egg.console_prompt_type"))
				}
			}

			report.note("config.startup.userInteraction", validation.New("egg.console_prompt_hint"))
		}

		if len(done) > 16 {
			report.fail("config.startup.done", validation.New("egg.readiness_limit"))
		}

		for _, value := range done {
			if value == "" || len(value) > 512 || strings.Contains(value, "{{") {
				report.fail("config.startup.done", validation.New("egg.readiness_marker"))
			}
		}

		if len(done) == 1 && !strings.HasPrefix(done[0], "/") && !strings.Contains(done[0], "{{") {
			ember.Ready = done[0]
		} else if len(done) > 0 {
			ember.Readiness = &model.Readiness{}

			for _, value := range done {
				match := model.ReadinessMatch{Value: value}
				if strings.HasPrefix(value, "/") {
					pattern, err := eggRegex(value)
					if err != nil {
						report.fail("config.startup.done", err)
						continue
					}

					match.Value, match.Regex = pattern, true
				}

				ember.Readiness.Any = append(ember.Readiness.Any, match)
			}
		}
	}

	var logging struct {
		Custom   bool   `json:"custom"`
		Location string `json:"location"`
	}
	if err := eggObject(logs, &logging); err != nil || logging.Custom {
		report.fail("config.logs", validation.New("egg.custom_log"))
	}
}

func convertEggFiles(raw json.RawMessage, variables []model.Variable, report *EmberPreview) []model.ConfigFile {
	var files map[string]json.RawMessage
	if err := eggObject(raw, &files); err != nil {
		report.fail("config.files", validation.New("egg.config_files"))
		return nil
	}

	configs := []model.ConfigFile{}

	for _, name := range sortedKeys(files) {
		path := "config.files." + name

		var file struct {
			Parser model.ConfigParser         `json:"parser"`
			Find   map[string]json.RawMessage `json:"find"`
		}
		if err := strictDefinition(files[name], &file); err != nil {
			report.fail(path, validation.New("egg.config_settings"))
			continue
		}

		if file.Parser == "yml" {
			file.Parser = model.ConfigParserYAML
		}

		if !slices.Contains([]model.ConfigParser{model.ConfigParserProperties, model.ConfigParserJSON, model.ConfigParserYAML, model.ConfigParserINI, model.ConfigParserFile}, file.Parser) {
			report.fail(path+".parser", validation.New("egg.config_parsers"))
			continue
		}

		config := model.ConfigFile{Path: name, Parser: file.Parser, Values: map[string]string{}, Create: true}
		for _, key := range sortedKeys(file.Find) {
			if err := model.ConfigKey(file.Parser, key); err != nil {
				report.fail(path+".find."+key, err)
				continue
			}

			value := file.Find[key]

			text, err := eggScalar(value)
			if err != nil || bytes.Equal(value, []byte("null")) {
				report.fail(path+".find."+key, validation.New("egg.scalar_replacements"))
				continue
			}

			config.Values[key] = eggTemplate(text, variables, path+".find."+key, report)
		}

		configs = append(configs, config)
	}

	if len(configs) > 0 {
		report.note("config.files", validation.New("egg.config_rewrite"))
	}

	return configs
}
