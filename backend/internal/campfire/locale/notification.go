package locale

import (
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// Notification carries a presentation key and typed parameters. The original
// title and body remain the English fallback, including for pre-i18n rows.
type Notification struct {
	Key       string  `json:"key"`
	Name      string  `json:"name,omitempty"`
	Code      string  `json:"code,omitempty"`
	Value     float64 `json:"value,omitempty"`
	Threshold float64 `json:"threshold,omitempty"`
}

// Render presents a stored notification in the recipient's language.
func (m *Notification) Render(lang, title, body string) (string, string) {
	return For(lang).Notification(m, title, body)
}

// Notification translates authored templates, never host names, guidance or console output.
func (t Translator) Notification(m *Notification, title, body string) (string, string) {
	if m == nil || t.tag == English {
		return title, body
	}

	condition := t.catalog.Conditions[m.Code]
	if condition == "" {
		condition = m.Code
	}

	heading := t.Text("notification.alert.title", m.Name, condition)

	var description string

	switch m.Key {
	case "plugin.fault":
		heading = t.Text("notification.plugin.fault.title", m.Name)
		description = t.Text("notification.plugin.fault.body")
	case "test":
		heading = t.Text("notification.test.title")
		description = t.Text("notification.test.body")
	case "recovery":
		heading = t.Text("notification.recovery.title", m.Name, condition)
		description = t.Text("notification.recovery.body", condition)
	case "spark.health", "server.health", "server.quota":
		description = t.Text("notification." + m.Key)
	case "resource":
		p := message.NewPrinter(language.Make(t.tag))
		description = t.Text("notification.resource", condition, p.Sprintf("%.1f", m.Value), p.Sprintf("%.1f", m.Threshold))
	default:
		return title, body
	}

	if heading == "" || description == "" {
		return title, body
	}

	return heading, description
}
