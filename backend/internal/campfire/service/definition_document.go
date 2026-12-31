package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"

	"campfire/internal/shared/limits"
	"campfire/internal/shared/validation"

	"gopkg.in/yaml.v3"
)

// definitionDocument normalizes bounded JSON/YAML without accepting ambiguous keys or aliases.
func definitionDocument(data []byte) ([]byte, error) {
	if len(data) == 0 || len(data) > maxEmberBytes {
		return nil, validation.New("definition.size_limit")
	}

	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}))

	var value any

	var err error

	if len(data) > 0 && (data[0] == '{' || data[0] == '[') {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()

		remaining := limits.DocumentNodes

		value, err = jsonDocumentValue(decoder, 0, &remaining)
		if err != nil {
			return nil, err
		}

		if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
			return nil, validation.New("definition.json_multiple")
		}
	} else {
		decoder := yaml.NewDecoder(bytes.NewReader(data))

		var node yaml.Node
		if err := decoder.Decode(&node); err != nil {
			return nil, validation.New("definition.format_invalid")
		}

		var extra yaml.Node
		if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
			return nil, validation.New("definition.yaml_multiple")
		}

		remaining := limits.DocumentNodes

		value, err = yamlDocumentValue(&node, 0, &remaining)
		if err != nil {
			return nil, err
		}
	}

	if _, ok := value.(map[string]any); !ok {
		return nil, validation.New("definition.object_required")
	}

	return json.Marshal(value)
}

func jsonDocumentValue(d *json.Decoder, depth int, remaining *int) (any, error) {
	*remaining--
	if depth > 64 || *remaining < 0 {
		return nil, validation.New("definition.structure_limit")
	}

	token, err := d.Token()
	if err != nil {
		return nil, validation.New("definition.json_invalid")
	}

	delim, ok := token.(json.Delim)
	if !ok {
		return token, nil
	}

	switch delim {
	case '{':
		object := map[string]any{}

		for d.More() {
			raw, err := d.Token()
			if err != nil {
				return nil, validation.New("definition.json_object")
			}

			key, ok := raw.(string)
			if !ok {
				return nil, validation.New("definition.json_key")
			}

			if _, exists := object[key]; exists {
				return nil, validation.New("definition.duplicate_key", key)
			}

			child, err := jsonDocumentValue(d, depth+1, remaining)
			if err != nil {
				return nil, err
			}

			object[key] = child
		}

		end, err := d.Token()
		if err != nil || end != json.Delim('}') {
			return nil, validation.New("definition.json_object")
		}

		return object, nil
	case '[':
		array := []any{}

		for d.More() {
			child, err := jsonDocumentValue(d, depth+1, remaining)
			if err != nil {
				return nil, err
			}

			array = append(array, child)
		}

		end, err := d.Token()
		if err != nil || end != json.Delim(']') {
			return nil, validation.New("definition.json_array")
		}

		return array, nil
	default:
		return nil, validation.New("definition.json_invalid")
	}
}

func yamlDocumentValue(n *yaml.Node, depth int, remaining *int) (any, error) {
	*remaining--
	if depth > 64 || *remaining < 0 {
		return nil, validation.New("definition.structure_limit")
	}

	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) != 1 {
			return nil, validation.New("definition.yaml_empty")
		}

		return yamlDocumentValue(n.Content[0], depth+1, remaining)
	case yaml.MappingNode:
		if n.Tag != "!!map" {
			return nil, validation.New("definition.yaml_custom_tag")
		}

		object := map[string]any{}

		for i := 0; i < len(n.Content); i += 2 {
			key := n.Content[i]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || key.Value == "<<" {
				return nil, validation.New("definition.yaml_key")
			}

			if _, ok := object[key.Value]; ok {
				return nil, validation.New("definition.duplicate_key", key.Value)
			}

			child, err := yamlDocumentValue(n.Content[i+1], depth+1, remaining)
			if err != nil {
				return nil, err
			}

			object[key.Value] = child
		}

		return object, nil
	case yaml.SequenceNode:
		if n.Tag != "!!seq" {
			return nil, validation.New("definition.yaml_custom_tag")
		}

		values := []any{}

		for _, child := range n.Content {
			value, err := yamlDocumentValue(child, depth+1, remaining)
			if err != nil {
				return nil, err
			}

			values = append(values, value)
		}

		return values, nil
	case yaml.ScalarNode:
		switch n.Tag {
		case "!!str", "!!timestamp":
			return n.Value, nil
		case "!!null":
			return nil, nil
		case "!!bool":
			value, err := strconv.ParseBool(strings.ToLower(n.Value))
			return value, err
		case "!!int", "!!float":
			var value any
			if err := n.Decode(&value); err != nil {
				return nil, validation.New("definition.yaml_number")
			}

			if number, ok := value.(float64); ok && (math.IsNaN(number) || math.IsInf(number, 0)) {
				return nil, validation.New("definition.yaml_nonfinite")
			}

			return value, nil
		default:
			return nil, validation.New("definition.yaml_scalar")
		}
	default:
		return nil, validation.New("definition.yaml_alias")
	}
}

func strictDefinitionDecoder(data []byte) *json.Decoder {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	return decoder
}

func strictDefinition(data []byte, target any) error {
	return strictDefinitionDecoder(data).Decode(target)
}
