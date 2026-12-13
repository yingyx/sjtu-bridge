// Command sdkgen emits read-only SDK bindings from reviewed, unscoped Go
// contracts. Run at the repository root. No Broker, credentials or network.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/capabilities"
	"github.com/yingyx/sjtu-bridge/internal/policy"
)

type field struct {
	name, kind         string
	optional, nullable bool
}
type model struct {
	name   string
	fields []field
}
type read struct {
	id, title, name, item, response string
	query                           model
}

// Keep the small original convenience API. Every query also has a canonical
// method derived from its stable capability ID, independent of CLI routes.
type shortcut struct{ name, input, goInput string }

var shortcuts = map[string]shortcut{
	contracts.AssignmentsCapability:           {"assignments", "CourseQuery", "AssignmentQuery"},
	"canvas.courses.list":                     {"courses", "Scope", "CanvasQuery"},
	"canvas.todo.list":                        {"canvas_todo", "CourseQuery", "CanvasQuery"},
	contracts.TimetableCapability:             {"timetable", "CampusQuery", "CampusQuery"},
	contracts.TimetableTermsCapability:        {"terms", "CampusQuery", "CampusQuery"},
	contracts.ExamsCapability:                 {"exams", "CampusQuery", "CampusQuery"},
	contracts.ActivityRegistrationsCapability: {"registrations", "CampusQuery", "CampusQuery"},
	contracts.CalendarEventsCapability:        {"calendar_events", "CampusQuery", "CampusQuery"},
}

var identifier = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
var capabilityID = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)

func pascal(s string) string {
	var b strings.Builder
	for _, part := range strings.Split(s, "_") {
		if part == "" {
			panic("invalid identifier: " + s)
		}
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return b.String()
}

func eligible(c contracts.Capability) bool {
	return policy.ExecutableRead(c) && c.Delivery == contracts.QueryDelivery && !contracts.DeliversContent(c.ID)
}

type schema struct {
	Type       string            `json:"type"`
	Properties map[string]schema `json:"properties"`
	Patterns   map[string]schema `json:"patternProperties"`
	Items      *schema           `json:"items"`
	Required   []string          `json:"required"`
	Additional *bool             `json:"additionalProperties"`
}

// Reject new wire shapes explicitly rather than quietly emitting an untyped
// input. Length, enum, scope and cross-field rules remain authoritative in Go.
func inputKind(s schema) string {
	switch s.Type {
	case "string", "integer", "boolean":
		return s.Type
	case "array":
		if s.Items != nil && s.Items.Type == "string" {
			return "[]string"
		}
	case "object":
		if len(s.Patterns) == 1 && len(s.Properties) == 0 && s.Additional != nil && !*s.Additional {
			for _, v := range s.Patterns {
				if inputKind(v) == "[]string" {
					return "features"
				}
			}
		}
	}
	return ""
}

func queryModel(name string, raw []byte) (model, error) {
	var keys map[string]json.RawMessage
	if json.Unmarshal(raw, &keys) != nil {
		return model{}, fmt.Errorf("%s: invalid input", name)
	}
	for k := range keys {
		switch k {
		case "type", "properties", "required", "additionalProperties", "title", "description", "$schema":
		default:
			return model{}, fmt.Errorf("%s: unhandled input keyword %q", name, k)
		}
	}
	var s schema
	if json.Unmarshal(raw, &s) != nil || s.Type != "object" || s.Properties == nil || s.Additional == nil || *s.Additional || len(s.Patterns) > 0 {
		return model{}, fmt.Errorf("%s: expected closed object schema", name)
	}
	m := model{name: name}
	for _, k := range s.Required {
		if _, ok := s.Properties[k]; !ok {
			return model{}, fmt.Errorf("%s: missing property %q", name, k)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(s.Properties)) {
		t := inputKind(s.Properties[k])
		if !identifier.MatchString(k) || t == "" {
			return model{}, fmt.Errorf("%s: unsupported property %q", name, k)
		}
		m.fields = append(m.fields, field{k, t, !slices.Contains(s.Required, k), false})
	}
	return m, nil
}

func reads() ([]read, error) {
	var result []read
	seen := map[string]bool{}
	// Catalog enumerates reviewed definitions without scoped discovery, and
	// deliberately includes other modes. Never convert those modes to reads.
	for _, c := range capabilities.Catalog(contracts.PublicCapabilities()) {
		if !eligible(c) {
			continue
		}
		name := strings.ReplaceAll(c.ID, ".", "_")
		if !capabilityID.MatchString(c.ID) || !identifier.MatchString(name) || seen[pascal(name)] {
			return nil, fmt.Errorf("invalid or colliding SDK method %q", c.ID)
		}
		seen[pascal(name)] = true
		r := read{id: c.ID, name: name, title: c.Title}
		raw := c.InputSchema
		_, canvas := contracts.CanvasRules(c.ID)
		_, campus := contracts.CampusRules(c.ID)
		switch {
		case c.DataClass == contracts.PublicData:
			raw = contracts.PublicInputSchema(c.ID)
			r.item, r.response = "Item", "Response"
		case c.ID == contracts.AssignmentsCapability:
			r.item, r.response = "Assignment", "AssignmentResponse"
		case canvas:
			r.item, r.response = "CanvasRecord", "CanvasResponse"
		case campus:
			r.item, r.response = "CampusRecord", "CampusResponse"
		default:
			return nil, fmt.Errorf("no reviewed response type for %s", c.ID)
		}
		m, err := queryModel(pascal(name)+"Query", raw)
		if err != nil {
			return nil, err
		}
		r.query = m
		result = append(result, r)
	}
	return result, nil
}

// Only follow JSON fields reachable from the four data rows. Never reflect
// over storage, application connections or internal provider objects.
func rows() []model {
	var result []model
	seen := map[reflect.Type]bool{}
	var visit func(reflect.Type) string
	visit = func(t reflect.Type) string {
		switch t.Kind() {
		case reflect.String:
			return "string"
		case reflect.Bool:
			return "boolean"
		case reflect.Int, reflect.Int64:
			return "integer"
		case reflect.Float64:
			return "number"
		case reflect.Slice:
			if t.Elem().Kind() == reflect.Uint8 {
				panic("byte slices need an explicit wire encoding")
			}
			return "[]" + visit(t.Elem())
		case reflect.Struct:
			if t.Name() == "" || t.PkgPath() != reflect.TypeFor[contracts.Item]().PkgPath() {
				panic("unsupported output type: " + t.String())
			}
			if seen[t] {
				return t.Name()
			}
			seen[t] = true
			m := model{name: t.Name()}
			for _, f := range reflect.VisibleFields(t) {
				if !f.IsExported() {
					continue
				}
				key, tag, _ := strings.Cut(f.Tag.Get("json"), ",")
				if key == "-" {
					continue
				}
				if !identifier.MatchString(key) {
					panic("unsupported response field: " + t.String() + "." + key)
				}
				opt := slices.Contains(strings.Split(tag, ","), "omitempty")
				ft := f.Type
				ptr := ft.Kind() == reflect.Pointer
				if ptr {
					ft = ft.Elem()
				}
				m.fields = append(m.fields, field{key, visit(ft), opt, ptr && !opt})
			}
			result = append(result, m)
			return t.Name()
		default:
			panic("unsupported response type: " + t.String())
		}
	}
	visit(reflect.TypeFor[contracts.Item]())
	visit(reflect.TypeFor[contracts.Assignment]())
	visit(reflect.TypeFor[contracts.CampusRecord]())
	visit(reflect.TypeFor[contracts.CanvasRecord]())
	return result
}

func generate() (map[string][]byte, error) {
	ops, err := reads()
	if err != nil {
		return nil, err
	}
	out := rows()
	goFile, err := format.Source(goSource(ops))
	if err != nil {
		return nil, err
	}
	return map[string][]byte{
		"client/reads_generated.go":           goFile,
		"sdk/QUERIES.md":                      reference(ops),
		"sdk/python/sjtu_bridge/generated.py": pythonSource(ops, out),
		"sdk/typescript/src/generated.ts":     typescriptSource(ops, out),
		"sdk/rust/src/generated.rs":           rustSource(ops, out),
	}, nil
}

func main() {
	check := flag.Bool("check", false, "report stale bindings without writing files")
	flag.Parse()
	if _, err := os.Stat("go.mod"); err != nil || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "Run go run ./internal/sdkgen [-check] at the repository root")
		os.Exit(2)
	}
	files, err := generate()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	stale := false
	for _, path := range slices.Sorted(maps.Keys(files)) {
		want := files[path]
		got, err := os.ReadFile(path)
		if err == nil && bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
			continue
		}
		if *check {
			fmt.Fprintln(os.Stderr, "stale:", path)
			stale = true
			continue
		}
		if err != nil && !os.IsNotExist(err) {
			panic(err)
		}
		if err == nil && !bytes.Contains(bytes.SplitN(got, []byte("\n"), 2)[0], []byte(header)) {
			panic("refusing to replace non-generated file: " + path)
		}
		if err := os.WriteFile(path, want, 0644); err != nil {
			panic(err)
		}
		fmt.Println(path)
	}
	if stale {
		fmt.Fprintln(os.Stderr, "Run go run ./internal/sdkgen")
		os.Exit(1)
	}
}
