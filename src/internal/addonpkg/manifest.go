package addonpkg

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func Parse(data []byte) (*webv1.Manifest, error) {
	if len(data) > MaxManifest {
		return nil, errors.New("addon.json exceeds 512 KiB")
	}
	doc, err := decode("addon.json", data)
	if err != nil {
		return nil, err
	}
	schema, _ := compile()
	if err = check("addon.json", schema, doc); err != nil {
		if issue := explain(doc); issue != nil {
			return nil, issue
		}
		return nil, err
	}
	translate(doc, true)
	wire, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	m := &webv1.Manifest{}
	if err = protojson.Unmarshal(wire, m); err != nil {
		return nil, errors.New("addon.json: invalid widget definition")
	}
	if err = semantics(m); err != nil {
		return nil, err
	}
	return m, nil
}

// Validate rechecks a runner-provided binary manifest at the server boundary.
// Round trip the exact published format so neither reader skips schema checks.
func Validate(m *webv1.Manifest) error {
	if m == nil || proto.Size(m) > MaxManifest {
		return errors.New("addon.json: missing or too large")
	}
	wire, err := protojson.Marshal(m)
	if err != nil {
		return errors.New("addon.json: invalid manifest")
	}
	doc, err := decode("addon.json", wire)
	if err != nil {
		return err
	}
	translate(doc, false)
	raw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	restored, err := Parse(raw)
	if err != nil {
		return err
	}
	if !proto.Equal(m, restored) {
		return errors.New("addon.json: unexpected manifest fields")
	}
	return nil
}

func obj(v any) object  { o, _ := v.(object); return o }
func array(v any) []any { a, _ := v.([]any); return a }

// The manifest uses compact tuples for predicates and sorting. The wire uses
// named fields, including a message to distinguish an empty count from sum.
func tuples(v any, toWire, sort bool) []any {
	rows := array(v)
	if rows == nil {
		return []any{}
	}
	for i, row := range rows {
		if toWire {
			a := array(row) // tuple lengths were checked by the schema
			if sort {
				rows[i] = object{"field": a[0], "direction": a[1]}
			} else {
				rows[i] = object{"field": a[0], "operator": a[1], "value": a[2]}
			}
		} else {
			m := obj(row)
			if sort {
				rows[i] = []any{m["field"], m["direction"]}
			} else {
				rows[i] = []any{m["field"], m["operator"], m["value"]}
			}
		}
	}
	return rows
}

func translate(doc object, toWire bool) {
	if !toWire && doc["may"] == nil {
		doc["may"] = []any{}
	}
	for _, w := range array(obj(doc["provides"])["widgets"]) {
		v := obj(obj(w)["view"])
		if v == nil {
			continue
		}
		if !toWire {
			if g, ok := v["groupBy"]; ok {
				delete(v, "groupBy")
				v["group_by"] = g
			}
			if tone := obj(v["tone"]); tone != nil && tone["map"] == nil {
				tone["map"] = object{}
			}
		}
		if v["where"] != nil {
			v["where"] = tuples(v["where"], toWire, false)
		}
		if v["sort"] != nil {
			v["sort"] = tuples(v["sort"], toWire, true)
		}
		for _, size := range []string{"S", "M", "L"} {
			dr := obj(v[size])
			fig := obj(dr["figure"])
			if count, ok := fig["count"]; ok {
				if toWire {
					fig["count"] = object{"where": tuples(count, true, false)}
				} else {
					fig["count"] = tuples(obj(count)["where"], false, false)
				}
			}
			// Non-optional strings with an empty value are omitted by protojson.
			if !toWire {
				if l := obj(dr["list"]); l != nil {
					if l["text"] == nil {
						l["text"] = ""
					}
					if l["end"] == nil {
						l["end"] = ""
					}
				}
				for _, c := range array(obj(dr["table"])["columns"]) {
					if col := obj(c); col != nil {
						if col["title"] == nil {
							col["title"] = ""
						}
						if col["value"] == nil {
							col["value"] = ""
						}
					}
				}
			}
		}
	}
}

func explain(doc object) error {
	p := obj(doc["provides"])
	if doc["kind"] == "control" && p["widgets"] != nil {
		return errors.New("addon.json: provides.widgets is not allowed for a control add-on.")
	}
	for _, w := range array(p["widgets"]) {
		widget := obj(w)
		id, _ := widget["id"].(string)
		sizes := array(widget["sizes"])
		for i, s := range []string{"S", "M", "L"} {
			name := []string{"Small", "Medium", "Large"}[i]
			offered := slices.Contains(sizes, any(s))
			if widget["size"] == s && !offered {
				return fmt.Errorf("addon.json: The widget %.32q starts at %s, which it does not offer.", id, name)
			}
			if offered && obj(widget["view"])[s] == nil {
				return fmt.Errorf("addon.json: The widget %.32q has no drawing for %s.", id, name)
			}
		}
	}
	return nil
}

func PublicID(id string) bool {
	return id != "own" && id != "studio" && !strings.HasPrefix(id, "studio-")
}
