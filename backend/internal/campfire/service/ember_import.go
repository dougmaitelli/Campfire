package service

import (
	"context"
	"encoding/json"
	"slices"

	"campfire/internal/campfire/locale"
	"campfire/internal/shared/model"
	"campfire/internal/shared/validation"
)

// ImportOptions controls explicit selection and acknowledgement during conversion.
type ImportOptions struct {
	ReplaceID           string `json:"-"`
	AcknowledgeWarnings bool   `json:"acknowledge_warnings,omitempty"`
	SourceURL           string `json:"source_url,omitempty"`
}

// ImportIssue identifies a field that needs attention before an Egg can be used.
type ImportIssue struct {
	reason        error
	Field         string `json:"field"`
	Message       string `json:"message"`
	Informational bool   `json:"informational,omitempty"`
}

// EmberPreview is a non-persisting conversion result shared by all import sources.
type EmberPreview struct {
	Format     string        `json:"format"`
	Definition string        `json:"definition"`
	Ember      *model.Ember  `json:"ember"`
	Warnings   []ImportIssue `json:"warnings"`
	Errors     []ImportIssue `json:"errors"`
}

// Localized returns a presentation copy, never modifying the imported definition,
// its origin metadata or any preview cached by the update service.
func (p EmberPreview) Localized(language string) EmberPreview {
	if language != "pt" {
		return p
	}

	translate := func(issues []ImportIssue) []ImportIssue {
		items := slices.Clone(issues)
		for i := range items {
			if text := locale.PortugueseValidation(items[i].reason); text != "" {
				items[i].Message = text
			}
		}

		return items
	}
	p.Errors = translate(p.Errors)
	p.Warnings = translate(p.Warnings)

	return p
}

func (p *EmberPreview) fail(field string, message error) {
	p.Errors = append(p.Errors, ImportIssue{Field: field, Message: message.Error(), reason: message})
}
func (p *EmberPreview) warn(field string, message error) {
	p.Warnings = append(p.Warnings, ImportIssue{Field: field, Message: message.Error(), reason: message})
}

func (p *EmberPreview) note(field string, message error) {
	p.Warnings = append(p.Warnings, ImportIssue{Field: field, Message: message.Error(), reason: message, Informational: true})
}

// PreviewEmber auto-detects native Embers and supported Egg exports without executing scripts.
func PreviewEmber(data []byte, options ImportOptions) EmberPreview {
	report := EmberPreview{Format: "unknown", Definition: string(data), Warnings: []ImportIssue{}, Errors: []ImportIssue{}}

	normalized, err := definitionDocument(data)
	if err != nil {
		report.fail("definition", err)
		return report
	}

	var marker struct {
		Schema *int `json:"schema"`
		Meta   struct {
			Version string `json:"version"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(normalized, &marker); err != nil {
		report.fail("definition", validation.New("Invalid format marker."))
		return report
	}

	var ember model.Ember

	if marker.Schema != nil {
		report.Format = "ember"
		if marker.Meta.Version != "" {
			report.fail("meta.version", validation.New("Do not mix Ember and Egg schemas."))
			return report
		}

		if err := strictDefinition(normalized, &ember); err != nil {
			report.fail("definition", err)
			return report
		}
	} else {
		report.Format = marker.Meta.Version
		switch report.Format {
		case "PTDL_v1", "PTDL_v2", "PLCN_v1", "PLCN_v2", "PLCN_v3":
			ember = convertEgg(normalized, &report)
		default:
			report.fail("meta.version", validation.New("Supported Egg versions are PTDL_v1/v2 and PLCN_v1/v2/v3."))
			return report
		}
	}

	ember.ID = ""
	if options.SourceURL != "" {
		// A URL import must keep the address the user chose, even when the
		// upstream definition declares a stale or different update URL.
		ember.UpdateURL = options.SourceURL
	} else if ember.UpdateURL == "" && ember.Origin != nil {
		ember.UpdateURL = ember.Origin.UpdateURL
	}

	if len(report.Errors) == 0 {
		if err := validateEmber(&ember); err != nil {
			report.fail("ember", err)
		}
	}

	if len(report.Errors) == 0 {
		report.Ember = &ember
	}

	return report
}

// ImportDefinition rechecks the original document and stores only a validated native revision.
func (s *EmberService) ImportDefinition(ctx context.Context, data []byte, options ImportOptions) (model.Ember, error) {
	report := PreviewEmber(data, options)
	if len(report.Errors) > 0 {
		return model.Ember{}, validation.Detail(ErrInvalidEmber, "%s: %v", report.Errors[0].Field, report.Errors[0].reason)
	}

	if slices.ContainsFunc(report.Warnings, func(issue ImportIssue) bool { return !issue.Informational }) && !options.AcknowledgeWarnings {
		return model.Ember{}, validation.Detail(ErrInvalidEmber, "review and acknowledge compatibility warnings before importing")
	}

	if options.ReplaceID != "" {
		return s.Replace(ctx, options.ReplaceID, *report.Ember)
	}

	return s.Import(ctx, *report.Ember)
}
