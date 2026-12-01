package spec

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

type validationCache struct {
	mu      sync.Mutex
	checked bool
	err     error
	schemas map[string]*jsonschema.Schema
}

type localSchemasOnly struct{}

func (localSchemasOnly) Load(string) (any, error) {
	return nil, fmt.Errorf("external schema loading is disabled")
}

// Validate enforces JSON Schema 2020-12 with format assertions and no external
// loading. Compiled schemas are reused only within this immutable registry.
func (r *Registry) Validate(schema any, value any) error {
	if err := guardJSON(value, 0); err != nil {
		return err
	}
	compiled, err := r.validator(schema)
	if err != nil {
		return err
	}
	if err := compiled.Validate(value); err != nil {
		return validationMessage(err)
	}
	return nil
}

func (r *Registry) validator(schema any) (*jsonschema.Schema, error) {
	if schema == nil {
		schema = Object{}
	}
	if err := guardJSON(schema, 0); err != nil {
		return nil, fmt.Errorf("invalid schema: %w", err)
	}
	encoded, err := json.Marshal(schema)
	if err != nil {
		return nil, fmt.Errorf("invalid JSON schema")
	}
	r.validation.mu.Lock()
	defer r.validation.mu.Unlock()
	if !r.validation.checked {
		r.validation.err = guardJSON(r.Document, 0)
		r.validation.checked = true
		r.validation.schemas = map[string]*jsonschema.Schema{}
	}
	if r.validation.err != nil {
		return nil, fmt.Errorf("invalid schema document: %w", r.validation.err)
	}
	if compiled := r.validation.schemas[string(encoded)]; compiled != nil {
		return compiled, nil
	}
	document := Object{}
	for key, value := range r.Document {
		document[key] = value
	}
	defs := Object{}
	if original, ok := document["$defs"].(map[string]any); ok {
		for key, value := range original {
			defs[key] = value
		}
	}
	defs["__eve_cli_validation"] = schema
	document["$defs"] = defs
	const resource = "https://eve-cli.invalid/spec.json"
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.AssertFormat()
	compiler.UseLoader(localSchemasOnly{})
	for _, format := range []string{"int32", "int64"} {
		bits := 32
		if format == "int64" {
			bits = 64
		}
		compiler.RegisterFormat(&jsonschema.Format{Name: format, Validate: func(value any) error {
			switch value.(type) {
			case json.Number, float64, int, int32, int64:
			default:
				return nil
			}
			number, ok := new(big.Rat).SetString(fmt.Sprint(value))
			if !ok || !number.IsInt() || !number.Num().IsInt64() {
				return fmt.Errorf("expected signed integer")
			}
			n := number.Num().Int64()
			if bits == 32 && (n < math.MinInt32 || n > math.MaxInt32) {
				return fmt.Errorf("expected signed 32-bit integer")
			}
			return nil
		}})
	}
	compiler.RegisterFormat(&jsonschema.Format{Name: "double", Validate: func(value any) error {
		if number, ok := value.(json.Number); ok {
			if _, err := number.Float64(); err != nil {
				return fmt.Errorf("expected finite double")
			}
		}
		return nil
	}})
	if err := compiler.AddResource(resource, document); err != nil {
		return nil, fmt.Errorf("invalid local JSON schema")
	}
	compiled, err := compiler.Compile(resource + "#/$defs/__eve_cli_validation")
	if err != nil {
		return nil, fmt.Errorf("invalid or unsupported local JSON schema; external schema loading is disabled")
	}
	r.validation.schemas[string(encoded)] = compiled
	return compiled, nil
}

var numberSyntax = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

// Bound nesting and rational-number work before invoking the schema engine.
// This also rejects invalid json.Number values supplied by internal callers.
func guardJSON(value any, depth int) error {
	if depth > 64 {
		return fmt.Errorf("JSON nesting exceeds 64 levels")
	}
	switch value := value.(type) {
	case json.Number:
		text := value.String()
		if len(text) > 1024 || !numberSyntax.MatchString(text) {
			return fmt.Errorf("invalid or oversized JSON number")
		}
		if i := strings.IndexAny(text, "eE"); i >= 0 {
			exponent, err := strconv.ParseInt(text[i+1:], 10, 32)
			if err != nil || exponent < -4096 || exponent > 4096 {
				return fmt.Errorf("JSON numeric exponent exceeds supported range")
			}
		}
	case float64:
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return fmt.Errorf("invalid JSON number")
		}
	case nil, bool, string, int, int32, int64:
	case []any:
		for _, child := range value {
			if err := guardJSON(child, depth+1); err != nil {
				return err
			}
		}
	case map[string]any:
		for _, child := range value {
			if err := guardJSON(child, depth+1); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("value is not JSON")
	}
	return nil
}

// Library diagnostics can include rejected values. Report paths and rules only,
// keeping body contents and credentials out of CLI errors.
func validationMessage(err error) error {
	var failure *jsonschema.ValidationError
	if !errors.As(err, &failure) {
		return fmt.Errorf("JSON schema validation failed")
	}
	for len(failure.Causes) > 0 {
		failure = failure.Causes[0]
	}
	path := ""
	for _, part := range failure.InstanceLocation {
		path += "/" + strings.ReplaceAll(strings.ReplaceAll(part, "~", "~0"), "/", "~1")
	}
	if path == "" {
		path = "/"
	}
	rule := "schema"
	if keys := failure.ErrorKind.KeywordPath(); len(keys) > 0 {
		rule = keys[0]
	}
	reason := "violates " + rule
	switch detail := failure.ErrorKind.(type) {
	case *kind.Type:
		reason = "expected " + strings.Join(detail.Want, " or ")
	case *kind.Format:
		reason = "expected format " + detail.Want
	case *kind.Required:
		reason = "missing required fields " + strings.Join(detail.Missing, ", ")
	case *kind.UniqueItems:
		reason = "array items must be unique"
	}
	return fmt.Errorf("at %q: %s", path, reason)
}
