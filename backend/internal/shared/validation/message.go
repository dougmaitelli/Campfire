// Package validation represents user-facing diagnostics without choosing a UI language.
package validation

import "fmt"

// Message retains the authored template separately from operator input, field names
// and parser diagnostics. Error always renders English, including in operational logs.
type Message struct {
	template string
	args     []any
	cause    error
	prefix   bool
}

// New returns a stand-alone validation diagnostic.
func New(template string, args ...any) *Message { return &Message{template: template, args: args} }

// Failure attaches a more actionable explanation to a domain error.
func Failure(cause error, template string, args ...any) *Message {
	return &Message{cause: cause, template: template, args: args}
}

// Detail keeps the original category prefix in the English API message.
func Detail(cause error, template string, args ...any) *Message {
	return &Message{cause: cause, prefix: true, template: template, args: args}
}
func (m *Message) Unwrap() error { return m.cause }
func (m *Message) Error() string {
	s := m.template
	if len(m.args) > 0 {
		s = fmt.Sprintf(s, m.args...)
	}

	if m.prefix {
		return m.cause.Error() + ": " + s
	}

	return s
}

// Translate formats only trusted templates. Strings supplied as arguments are never
// translated, even if their contents happen to be a valid catalog key.
func (m *Message) Translate(catalog map[string]string, nested func(error) string) string {
	tpl, ok := catalog[m.template]
	if !ok {
		return ""
	}

	if len(m.args) == 0 {
		return tpl
	}

	args := make([]any, len(m.args))
	for i, arg := range m.args {
		args[i] = arg
		if e, ok := arg.(error); ok {
			if text := nested(e); text != "" {
				args[i] = text
			}
		}
	}

	return fmt.Sprintf(tpl, args...)
}
