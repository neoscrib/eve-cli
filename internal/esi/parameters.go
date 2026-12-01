package esi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/neoscrib/eve-cli/internal/spec"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

type Pair struct{ Key, Value string }

func Parse(args []string) ([]Pair, error) {
	p := make([]Pair, 0, len(args))
	for _, a := range args {
		k, v, ok := strings.Cut(a, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("expected param=value, got %q", a)
		}
		p = append(p, Pair{k, v})
	}
	return p, nil
}

type Request struct {
	Method string          `json:"method"`
	URL    string          `json:"url"`
	Header http.Header     `json:"headers"`
	Body   json.RawMessage `json:"body,omitempty"`
}

func Decode(b []byte) (any, error) {
	var v any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if e := d.Decode(&v); e != nil {
		return nil, e
	}
	var extra any
	if e := d.Decode(&extra); e == nil {
		return nil, fmt.Errorf("multiple JSON values")
	} else if e != io.EOF {
		return nil, e
	}
	return v, nil
}
func Validate(r *spec.Registry, s spec.Object, v any) error { return validate(r, s, v, 0) }
func validate(r *spec.Registry, s spec.Object, v any, depth int) error {
	if depth > 64 {
		return fmt.Errorf("schema nesting exceeds limit")
	}
	var e error
	s, e = r.Resolve(s)
	if e != nil {
		return e
	}
	for _, kind := range []string{"allOf", "anyOf", "oneOf"} {
		if list, ok := s[kind].([]any); ok {
			n := 0
			for _, sub := range list {
				if validate(r, sub.(map[string]any), v, depth+1) == nil {
					n++
				}
			}
			if (kind == "allOf" && n != len(list)) || (kind == "anyOf" && n == 0) || (kind == "oneOf" && n != 1) {
				return fmt.Errorf("value does not satisfy %s", kind)
			}
		}
	}
	if values, ok := s["enum"].([]any); ok {
		b, _ := json.Marshal(v)
		found := false
		for _, x := range values {
			a, _ := json.Marshal(x)
			if bytes.Equal(a, b) {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("value must be one of %v", values)
		}
	}
	typ := spec.String(s, "type")
	if types, ok := s["type"].([]any); ok {
		for _, t := range types {
			cp := spec.Object{}
			for k, x := range s {
				cp[k] = x
			}
			cp["type"] = t
			if validate(r, cp, v, depth+1) == nil {
				return nil
			}
		}
		return fmt.Errorf("unexpected value type")
	}
	switch typ {
	case "null":
		if v != nil {
			return fmt.Errorf("expected null")
		}
	case "string":
		str, ok := v.(string)
		if !ok {
			return fmt.Errorf("expected string")
		}
		if pattern := spec.String(s, "pattern"); pattern != "" {
			re, e := regexp.Compile(pattern)
			if e != nil {
				return fmt.Errorf("unsupported schema pattern")
			}
			if !re.MatchString(str) {
				return fmt.Errorf("string does not match pattern")
			}
		}
		if min, ok := s["minLength"].(float64); ok && len([]rune(str)) < int(min) {
			return fmt.Errorf("string too short")
		}
		if max, ok := s["maxLength"].(float64); ok && len([]rune(str)) > int(max) {
			return fmt.Errorf("string too long")
		}

	case "integer", "number":
		num, ok := v.(json.Number)
		if !ok {
			return fmt.Errorf("expected %s", typ)
		}
		if typ == "integer" {
			if n, e := num.Int64(); e != nil {
				return fmt.Errorf("expected signed 64-bit integer")
			} else if spec.String(s, "format") == "int32" && (n < -2147483648 || n > 2147483647) {
				return fmt.Errorf("expected signed 32-bit integer")
			}
		}
		f, e := num.Float64()
		if e != nil {
			return e
		}
		if min, ok := s["minimum"].(float64); ok && f < min {
			return fmt.Errorf("value below minimum %v", min)
		}
		if max, ok := s["maximum"].(float64); ok && f > max {
			return fmt.Errorf("value above maximum %v", max)
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("expected boolean")
		}
	case "array":
		a, ok := v.([]any)
		if !ok {
			return fmt.Errorf("expected array")
		}
		if min, ok := s["minItems"].(float64); ok && len(a) < int(min) {
			return fmt.Errorf("too few items")
		}
		if max, ok := s["maxItems"].(float64); ok && len(a) > int(max) {
			return fmt.Errorf("too many items")
		}
		for _, x := range a {
			if item, ok := s["items"].(map[string]any); ok {
				if e := validate(r, item, x, depth+1); e != nil {
					return e
				}
			}
		}
	case "object":
		obj, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("expected object")
		}
		if required, ok := s["required"].([]any); ok {
			for _, k := range required {
				if _, ok := obj[k.(string)]; !ok {
					return fmt.Errorf("missing body field %s", k)
				}
			}
		}
		props, _ := s["properties"].(map[string]any)
		for k, x := range obj {
			if sub, ok := props[k].(map[string]any); ok {
				if e := validate(r, sub, x, depth+1); e != nil {
					return fmt.Errorf("%s: %w", k, e)
				}
			} else if s["additionalProperties"] == false {
				return fmt.Errorf("unknown body field %s", k)
			}
		}
	}
	return nil
}
func scalar(r *spec.Registry, s spec.Object, value string) (any, error) {
	s, e := r.Resolve(s)
	if e != nil {
		return nil, e
	}
	var v any = value
	switch spec.String(s, "type") {
	case "integer", "number":
		v = json.Number(value)
	case "boolean":
		if value != "true" && value != "false" {
			return nil, fmt.Errorf("expected true or false")
		}
		v, _ = strconv.ParseBool(value)
	}
	return v, Validate(r, s, v)
}
func Build(r *spec.Registry, op spec.Operation, paths map[string]string, pairs []Pair, body []byte, date string) (Request, error) {
	req := Request{Method: op.Method, Header: http.Header{"X-Compatibility-Date": {date}, "User-Agent": {"eve/0.1.0"}, "Accept": {"application/json"}}}
	path := op.Path
	q := url.Values{}
	values := map[int][]string{}
	fields := []Pair{}
	for k, v := range paths {
		pairs = append([]Pair{{"path." + k, v}}, pairs...)
	}
	for _, pair := range pairs {
		if strings.HasPrefix(pair.Key, "body.") {
			fields = append(fields, pair)
			continue
		}
		matches := []int{}
		for i, p := range op.Parameters {
			if pair.Key == p.Name || pair.Key == p.In+"."+p.Name {
				matches = append(matches, i)
			}
		}
		if len(matches) != 1 {
			return req, fmt.Errorf("unknown or ambiguous parameter %q; use eve api describe %s (body fields use body.field=value)", pair.Key, op.ID)
		}
		i := matches[0]
		values[i] = append(values[i], pair.Value)
	}
	for i, p := range op.Parameters {
		vs := values[i]
		if p.In == "header" && strings.EqualFold(p.Name, "Authorization") {
			return req, fmt.Errorf("managed Authorization header is forbidden")
		}
		if p.Name == "X-Compatibility-Date" {
			if len(vs) > 0 {
				return req, fmt.Errorf("use --compatibility-date")
			}
			continue
		}
		if len(vs) == 0 {
			if p.Required {
				return req, fmt.Errorf("missing %s.%s; use eve api describe %s", p.In, p.Name, op.ID)
			}
			continue
		}
		if p.Name == "X-Tenant" && len(vs) > 0 && vs[0] != "tranquility" {
			return req, fmt.Errorf("only tranquility is supported by this snapshot")
		}
		s, e := r.Resolve(p.Schema)
		if e != nil {
			return req, e
		}
		array := spec.String(s, "type") == "array"
		if !array && len(vs) > 1 {
			return req, fmt.Errorf("%s cannot be repeated", p.Name)
		}
		if array {
			items, _ := s["items"].(map[string]any)
			a := []any{}
			for _, v := range vs {
				x, e := scalar(r, items, v)
				if e != nil {
					return req, fmt.Errorf("%s: %w", p.Name, e)
				}
				a = append(a, x)
			}
			if e := Validate(r, s, a); e != nil {
				return req, e
			}
		} else {
			if _, e := scalar(r, s, vs[0]); e != nil {
				return req, fmt.Errorf("%s: %w", p.Name, e)
			}
		}
		switch p.In {
		case "path":
			for _, v := range vs {
				if v == "." || v == ".." || strings.ContainsAny(v, "/\\") {
					return req, fmt.Errorf("invalid path segment for %s", p.Name)
				}
			}
			path = strings.ReplaceAll(path, "{"+p.Name+"}", url.PathEscape(strings.Join(vs, ",")))
		case "query":
			if array && (p.Explode == nil || *p.Explode) {
				for _, v := range vs {
					q.Add(p.Name, v)
				}
			} else {
				q.Set(p.Name, strings.Join(vs, ","))
			}
		case "header":
			req.Header.Set(p.Name, strings.Join(vs, ","))
		default:
			return req, fmt.Errorf("unsupported parameter location %s", p.In)
		}
	}
	if len(fields) > 0 {
		if len(body) > 0 {
			return req, fmt.Errorf("body.field assignments cannot be combined with --body or --body-file")
		}
		var err error
		body, err = bodyFields(r, op, fields)
		if err != nil {
			return req, err
		}
	}
	if op.Body != nil {
		b, e := r.Resolve(op.Body)
		if e != nil {
			return req, e
		}
		if len(body) == 0 && b["required"] == true {
			return req, fmt.Errorf("request requires --body or --body-file")
		}
		if len(body) > 0 {
			content, _ := b["content"].(map[string]any)
			media, ok := content["application/json"].(map[string]any)
			if !ok {
				return req, fmt.Errorf("only JSON request bodies supported for this operation")
			}
			v, e := Decode(body)
			if e != nil {
				return req, e
			}
			s, _ := media["schema"].(map[string]any)
			if e := Validate(r, s, v); e != nil {
				return req, e
			}
			req.Body = body
			req.Header.Set("Content-Type", "application/json")
		}
	} else if len(body) > 0 {
		return req, fmt.Errorf("operation does not accept a body")
	}
	req.URL = "https://esi.evetech.net" + path
	if len(q) > 0 {
		req.URL += "?" + q.Encode()
	}
	return req, nil
}
