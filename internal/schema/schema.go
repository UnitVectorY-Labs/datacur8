package schema

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

// Compiled holds a schema evaluator prepared for repeated item validation.
// Its schema is copied at compilation and must not be mutated afterwards.
type Compiled struct {
	resolved *jsonschema.Resolved
}

// Compile applies strict mode, validates the schema, and resolves its references.
func Compile(schemaMap map[string]any, strictMode string) (*Compiled, error) {
	adjusted := ApplyStrictMode(schemaMap, strictMode)
	schemaJSON, err := json.Marshal(adjusted)
	if err != nil {
		return nil, fmt.Errorf("marshaling schema: %w", err)
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(schemaJSON, &s); err != nil {
		return nil, fmt.Errorf("unmarshaling schema: %w", err)
	}
	resolved, err := s.Resolve(nil)
	if err != nil {
		return nil, fmt.Errorf("resolving schema: %w", err)
	}
	return &Compiled{resolved: resolved}, nil
}

// ValidateItem validates one item without copying, encoding, or resolving a schema.
func (c *Compiled) ValidateItem(data any) []error {
	if err := c.resolved.Validate(data); err != nil {
		return []error{errors.New(normalizeValidationError(err))}
	}
	return nil
}

// ValidateItem is a convenience for callers validating just one item. Pipeline
// callers should Compile once and reuse the returned evaluator instead.
func ValidateItem(schemaMap map[string]any, data any, strictMode string) []error {
	compiled, err := Compile(schemaMap, strictMode)
	if err != nil {
		return []error{err}
	}
	return compiled.ValidateItem(data)
}

var rationalNumberPattern = regexp.MustCompile(`^(?:minimum|maximum|exclusiveMinimum|exclusiveMaximum|multipleOf): (-?\d+/\d+) is `)

// normalizeValidationError only changes the number in a numeric keyword's leaf
// diagnostic. Ratios, dates, paths and enum/const values are literal user data.
func normalizeValidationError(err error) string {
	leaf := err
	for errors.Unwrap(leaf) != nil {
		leaf = errors.Unwrap(leaf)
	}
	message := leaf.Error()
	match := rationalNumberPattern.FindStringSubmatchIndex(message)
	if match == nil {
		return err.Error()
	}
	value := message[match[2]:match[3]]
	r := new(big.Rat)
	if _, ok := r.SetString(value); !ok {
		return err.Error()
	}
	f, _ := r.Float64()
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return err.Error()
	}
	normalized := message[:match[2]] + strconv.FormatFloat(f, 'g', -1, 64) + message[match[3]:]
	return strings.TrimSuffix(err.Error(), message) + normalized
}

// ApplyStrictMode returns a deep copy of the schema with strict_mode overlay applied.
func ApplyStrictMode(schemaMap map[string]any, mode string) map[string]any {
	copied := deepCopyMap(schemaMap)
	if mode == "ENABLED" || mode == "FORCE" {
		applyStrict(copied, mode)
	}
	return copied
}

// applyStrict recursively walks the schema and sets additionalProperties to false
// on object schemas according to the mode.
func applyStrict(schema map[string]any, mode string) {
	schemaType, _ := schema["type"].(string)
	isObject := schemaType == "object"

	if isObject {
		_, hasAP := schema["additionalProperties"]
		switch mode {
		case "ENABLED":
			if !hasAP {
				schema["additionalProperties"] = false
			}
		case "FORCE":
			schema["additionalProperties"] = false
		}
	}

	// Recurse into properties
	if props, ok := schema["properties"].(map[string]any); ok {
		for _, v := range props {
			if sub, ok := v.(map[string]any); ok {
				applyStrict(sub, mode)
			}
		}
	}

	// Recurse into items (for array of objects)
	if items, ok := schema["items"].(map[string]any); ok {
		applyStrict(items, mode)
	}

	// Recurse into allOf, anyOf, oneOf
	for _, keyword := range []string{"allOf", "anyOf", "oneOf"} {
		if arr, ok := schema[keyword].([]any); ok {
			for _, item := range arr {
				if sub, ok := item.(map[string]any); ok {
					applyStrict(sub, mode)
				}
			}
		}
	}

	// Recurse into additionalProperties if it's a schema object
	if ap, ok := schema["additionalProperties"].(map[string]any); ok {
		applyStrict(ap, mode)
	}

	// Recurse into if/then/else
	for _, keyword := range []string{"if", "then", "else", "not"} {
		if sub, ok := schema[keyword].(map[string]any); ok {
			applyStrict(sub, mode)
		}
	}

	// Recurse into patternProperties
	if pp, ok := schema["patternProperties"].(map[string]any); ok {
		for _, v := range pp {
			if sub, ok := v.(map[string]any); ok {
				applyStrict(sub, mode)
			}
		}
	}

	// Recurse into $defs / definitions
	for _, keyword := range []string{"$defs", "definitions"} {
		if defs, ok := schema[keyword].(map[string]any); ok {
			for _, v := range defs {
				if sub, ok := v.(map[string]any); ok {
					applyStrict(sub, mode)
				}
			}
		}
	}
}

// deepCopyMap creates a deep copy of a map[string]any.
func deepCopyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	result := make(map[string]any, len(m))
	for k, v := range m {
		result[k] = deepCopyValue(v)
	}
	return result
}

func deepCopyValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return deepCopyMap(val)
	case []any:
		cp := make([]any, len(val))
		for i, item := range val {
			cp[i] = deepCopyValue(item)
		}
		return cp
	default:
		return v
	}
}
