package esi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/neoscrib/eve-cli/internal/spec"
	"io"
	"net/http"
	"net/url"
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
	// Internal routing metadata; never sent as a header or included in previews.
	RateGroup string `json:"-"`
	// Verified application/character identity, stable across access-token rotation.
	RateIdentity string `json:"-"`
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
func Validate(r *spec.Registry, s any, v any) error { return r.Validate(s, v) }
func scalar(r *spec.Registry, s spec.Object, value string) (any, error) {
	s, e := r.Resolve(s)
	if e != nil {
		return nil, e
	}
	var v any = value
	switch spec.String(s, "type") {
	case "integer", "number":
		if !json.Valid([]byte(value)) {
			return nil, fmt.Errorf("expected a JSON number")
		}
		number := json.Number(value)
		if spec.String(s, "type") == "integer" {
			if _, err := number.Int64(); err != nil {
				return nil, fmt.Errorf("expected signed 64-bit integer")
			}
		}
		v = number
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
	if op.RateLimit != nil {
		req.RateGroup = op.RateLimit.Group
	}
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
				return req, fmt.Errorf("%s: %w; use eve api describe %s", p.Name, e, op.ID)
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
			s := media["schema"]
			if e := Validate(r, s, v); e != nil {
				return req, fmt.Errorf("request body: %w; use eve api describe %s", e, op.ID)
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
