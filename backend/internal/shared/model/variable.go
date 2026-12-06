package model

import (
	"math"
	"math/big"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"campfire/internal/shared/validation"
)

var integerValue = regexp.MustCompile(`^[+-]?(0|[1-9][0-9]*)$`)
var numericValue = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$`)

func decimalNumber(value string) (*big.Rat, error) {
	if len(value) > 8192 || !numericValue.MatchString(value) {
		return nil, validation.New("variable.decimal_required")
	}

	if _, exponent, ok := strings.Cut(strings.ToLower(value), "e"); ok {
		power, err := strconv.Atoi(exponent)
		if err != nil || power < -10000 || power > 10000 {
			return nil, validation.New("variable.decimal_exponent")
		}
	}

	number, ok := new(big.Rat).SetString(value)
	if !ok {
		return nil, validation.New("variable.decimal_value")
	}

	return number, nil
}

// NumericBound rejects source bounds that would lose precision in the native format.
func NumericBound(value string) (float64, error) {
	exact, err := decimalNumber(value)
	if err != nil {
		return 0, err
	}

	number, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
		return 0, validation.New("variable.nonfinite_bound")
	}

	encoded, err := decimalNumber(strconv.FormatFloat(number, 'g', -1, 64))
	if err != nil || exact.Cmp(encoded) != 0 {
		return 0, validation.New("variable.rounded_bound")
	}

	return number, nil
}

// VariableValidation preserves the supported Egg validation rules in native Embers.
type VariableValidation struct {
	Type      VariableType   `json:"type"`
	Format    VariableFormat `json:"format,omitempty"`
	Nullable  bool           `json:"nullable,omitempty"`
	Min       *float64       `json:"min,omitempty"`
	Max       *float64       `json:"max,omitempty"`
	MinLength *int           `json:"min_length,omitempty"`
	MaxLength *int           `json:"max_length,omitempty"`
	Choices   []string       `json:"choices,omitempty"`
}

// Validate checks that constraints are finite, bounded and internally consistent.
func (v VariableValidation) Validate() error {
	if !slices.Contains([]VariableType{VariableString, VariableInteger, VariableNumeric, VariableBoolean}, v.Type) {
		return validation.New("variable.type")
	}

	if v.Format != "" && (v.Format != VariableFormatURL || v.Type != VariableString) {
		return validation.New("variable.unsupported_format")
	}

	for _, bound := range []*float64{v.Min, v.Max} {
		if bound != nil && (math.IsNaN(*bound) || math.IsInf(*bound, 0)) {
			return validation.New("variable.numeric_bound")
		}
	}

	if (v.Min != nil || v.Max != nil) && v.Type != VariableInteger && v.Type != VariableNumeric {
		return validation.New("variable.bounds_require_number")
	}

	if v.Min != nil && v.Max != nil && *v.Min > *v.Max {
		return validation.New("variable.inverted_bounds")
	}

	for _, bound := range []*int{v.MinLength, v.MaxLength} {
		if bound != nil && (*bound < 0 || *bound > 8192) {
			return validation.New("variable.length")
		}
	}

	if (v.MinLength != nil || v.MaxLength != nil) && v.Type != VariableString {
		return validation.New("variable.length_requires_string")
	}

	if v.MinLength != nil && v.MaxLength != nil && *v.MinLength > *v.MaxLength {
		return validation.New("variable.inverted_length")
	}

	if len(v.Choices) > 128 {
		return validation.New("variable.choice_limit")
	}

	return nil
}

// ValidateValue applies native patterns and imported rules at both panel and Spark boundaries.
func (v Variable) ValidateValue(value string) error {
	if len(value) > 8192 || strings.ContainsRune(value, 0) || !utf8.ValidString(value) || v.Required && (value == "" || v.Validation != nil && strings.Trim(value, " \t\r\n\v") == "") {
		return validation.New("variable.invalid")
	}

	rules := v.Validation
	if rules != nil && rules.Nullable && value == "" && !v.Required {
		return nil
	}

	if v.Pattern != "" {
		pattern, err := regexp.Compile(v.Pattern)
		if err != nil || !pattern.MatchString(value) {
			return validation.New("variable.pattern")
		}
	}

	if rules == nil {
		return nil
	}

	if err := rules.Validate(); err != nil {
		return err
	}

	if rules.Format == VariableFormatURL && value != "" {
		parsed, err := url.Parse(value)
		if err != nil || !parsed.IsAbs() || parsed.Hostname() == "" || parsed.Opaque != "" || strings.Contains(value, "\\") || strings.ContainsFunc(value, func(ch rune) bool { return unicode.IsSpace(ch) || unicode.IsControl(ch) }) {
			return validation.New("variable.url_required")
		}
	}

	if len(rules.Choices) > 0 && !slices.Contains(rules.Choices, value) {
		return validation.New("variable.choice")
	}

	length := utf8.RuneCountInString(value)
	if rules.MinLength != nil && length < *rules.MinLength || rules.MaxLength != nil && length > *rules.MaxLength {
		return validation.New("variable.length_range")
	}

	if rules.Type == VariableBoolean && value != "0" && value != "1" {
		return validation.New("variable.boolean_value")
	}

	if rules.Type == VariableInteger || rules.Type == VariableNumeric {
		var number *big.Rat

		text := strings.Trim(value, " \t\r\n\v\f")

		if rules.Type == VariableInteger {
			if !integerValue.MatchString(text) {
				return validation.New("variable.integer_required")
			}

			integer, err := strconv.ParseInt(text, 10, 64)
			if err != nil {
				return validation.New("variable.integer_required")
			}

			number = new(big.Rat).SetInt64(integer)
		} else {
			parsed, err := decimalNumber(text)
			if err != nil {
				return validation.New("variable.number_required")
			}

			number = parsed
		}

		for _, bound := range []struct {
			value   *float64
			minimum bool
		}{{rules.Min, true}, {rules.Max, false}} {
			if bound.value == nil {
				continue
			}

			exact, err := decimalNumber(strconv.FormatFloat(*bound.value, 'g', -1, 64))
			if err != nil {
				return err
			}

			comparison := number.Cmp(exact)
			if bound.minimum && comparison < 0 || !bound.minimum && comparison > 0 {
				return validation.New("variable.numeric_range")
			}
		}
	}

	return nil
}
