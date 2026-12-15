// Package addonpkg checks declarative packages on both sides of the client link.
// No file supplied by an add-on is executed.
package addonpkg

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/schemas"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

const MaxManifest = 512 << 10

type object = map[string]any

// Only the reviewed schemas are compiled. A package cannot select or fetch a schema.
var compile = sync.OnceValues(func() (*jsonschema.Schema, *jsonschema.Schema) {
	const base = "https://lgtm.studio/schemas/"
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	for _, name := range []string{"addon.schema.json", "addons.schema.json"} {
		data, err := schemas.Addons.ReadFile(name)
		if err != nil {
			panic(err)
		}
		var s object
		if err = json.Unmarshal(data, &s); err != nil {
			panic(err)
		}
		// Reject process entry points at schema level. Besides being outside the
		// declarative runtime, their JavaScript path expression uses lookahead.
		if name == "addon.schema.json" {
			s["$defs"].(object)["machineRun"] = false
		}
		if err = c.AddResource(base+name, s); err != nil {
			panic(err)
		}
	}
	return c.MustCompile(base + "addon.schema.json"), c.MustCompile(base + "addons.schema.json")
})

// Read one JSON value with bounded nesting. Reject duplicate keys, including
// escaped spellings, so a package cannot present different grants to two parsers.
func value(d *json.Decoder, depth int) (any, error) {
	if depth > 32 {
		return nil, errors.New("too deeply nested")
	}
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch t {
	case json.Delim('{'):
		m := object{}
		for d.More() {
			k, err := d.Token()
			if err != nil {
				return nil, err
			}
			key, ok := k.(string)
			if _, dup := m[key]; !ok || dup {
				return nil, errors.New("invalid or duplicate key")
			}
			if m[key], err = value(d, depth+1); err != nil {
				return nil, err
			}
		}
		_, err = d.Token()
		return m, err
	case json.Delim('['):
		a := []any{}
		for d.More() {
			v, err := value(d, depth+1)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
		_, err = d.Token()
		return a, err
	default:
		return t, nil
	}
}

func decode(file string, data []byte) (object, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	v, err := value(d, 0)
	off := d.InputOffset()
	if err != nil || !utf8.Valid(data) || len(bytes.Trim(data[off:], " \t\r\n")) != 0 {
		return nil, fmt.Errorf("%s, line %d: the text is not valid JSON.", file, 1+bytes.Count(data[:off], []byte("\n")))
	}
	obj, ok := v.(object)
	if !ok {
		return nil, fmt.Errorf("%s must be an object", file)
	}
	return obj, nil
}

func check(file string, s *jsonschema.Schema, v object) error {
	if err := s.Validate(v); err != nil {
		// The validator's full error can include package contents. Report the
		// field path only, and never echo arbitrary property names from a map.
		var bad *jsonschema.ValidationError
		if errors.As(err, &bad) {
			for len(bad.Causes) != 0 {
				bad = bad.Causes[0]
			}
			if len(bad.InstanceLocation) > 0 {
				return fmt.Errorf("%s: invalid value at %.120q", file, strings.Join(bad.InstanceLocation, "."))
			}
		}
		return fmt.Errorf("%s: missing or invalid fields", file)
	}
	return nil
}

func CheckIndex(data []byte) error {
	doc, err := decode("addons.json", data)
	if err != nil {
		return err
	}
	_, s := compile()
	return check("addons.json", s, doc)
}
