package repositoryimport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

type drawingLabels struct {
	Kind, Area, Name, Screen, ScreenID, State, GroupKey string
}

// Names are display text. Group identity follows a component's definition
// or the agreed screen, even after a title or route changes.
func drawingName(label *pb.ImportLabel) drawingLabels {
	j := drawingLabels{State: uiWords(label.State)}
	identity := label.SourcePath + "\x00" + label.Symbol
	if label.Route == "" {
		j.Kind, j.Area, j.Name = "component", "Components", uiWords(label.Symbol)
		if j.Name == "" {
			j.Name = "Component"
		}
	} else {
		j.Kind = "screen"
		identity = "\x00" + label.Cell + "\x00" + label.Route
		j.Area, j.Screen = routeLabels(label.Route)
		if id := label.ScreenId; id != "" {
			j.ScreenID = id
			identity = "screen\x00" + label.Cell + "\x00" + id
			if title := uiWords(id); title != "" {
				j.Screen = title
				j.Area = areaPrefix(title, j.Area)
			}
			if title := uiWords(label.Title); title != "" {
				j.Screen = title
			}
		}
		j.Name = j.Screen
	}
	if j.State == "" || strings.EqualFold(j.State, j.Name) {
		j.State = "Default"
	}
	group := sha256.Sum256([]byte(identity))
	j.GroupKey = hex.EncodeToString(group[:])
	return j
}

var errDrawingLabels = errors.New("The drawing is missing its inventory labels.")

// LabelDrawing handles both an individual edit and a checked batch. Leave
// capture data and all editor-specific fields opaque, including numeric IDs.
func LabelDrawing(data []byte) ([]byte, error) {
	var input map[string]json.RawMessage
	if json.Unmarshal(data, &input) != nil || input == nil {
		return nil, errDrawingLabels
	}
	if string(input["Action"]) == `"prove"` {
		return data, nil
	}
	if raw, ok := input["Jobs"]; ok {
		var jobs []map[string]json.RawMessage
		if json.Unmarshal(raw, &jobs) != nil || len(jobs) == 0 || len(jobs) > 64 {
			return nil, errDrawingLabels
		}
		for _, job := range jobs {
			if err := labelDrawingJob(job); err != nil {
				return nil, err
			}
		}
		encoded, err := json.Marshal(jobs)
		if err != nil {
			return nil, err
		}
		input["Jobs"] = encoded
	} else if err := labelDrawingJob(input); err != nil {
		return nil, err
	}
	return json.Marshal(input)
}

func labelDrawingJob(job map[string]json.RawMessage) error {
	var label pb.ImportLabel
	if json.Unmarshal(job["Label"], &label) != nil || label.Cell == "" || label.SourcePath == "" {
		return errDrawingLabels
	}
	names := drawingName(&label)
	if kind, ok := job["Kind"]; ok && string(kind) != `"`+names.Kind+`"` {
		return errDrawingLabels
	}
	delete(job, "Label")
	for key, value := range map[string]string{"Kind": names.Kind, "Area": names.Area, "Name": names.Name, "Screen": names.Screen, "ScreenID": names.ScreenID, "State": names.State, "GroupKey": names.GroupKey} {
		encoded, err := json.Marshal(value)
		if err != nil {
			return err
		}
		job[key] = encoded
	}
	return nil
}

var (
	uiFingerprint = regexp.MustCompile(`(?i)\b(?:[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}|[0-9a-f]{8,})\b`)
	uiWordBreak   = regexp.MustCompile(`([\p{Ll}\d])(\p{Lu})`)
	uiSlug        = regexp.MustCompile(`^[\pL][\pL\pN_-]{0,63}$`)
)

func uiWords(raw string) string {
	if strings.HasPrefix(raw, "/") || strings.Contains(raw, "://") {
		return ""
	}
	raw = uiFingerprint.ReplaceAllString(raw, " ")
	raw = uiWordBreak.ReplaceAllString(raw, "$1 $2")
	words := strings.FieldsFunc(raw, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	text := []rune(strings.Join(words, " "))
	if len(text) == 0 {
		return ""
	}
	text[0] = unicode.ToUpper(text[0])
	return string(text)
}

// An inventory such as project-import-progress and project-import-extras
// names its area in the first word. A single screen name needs no page of its own.
func areaPrefix(label, fallback string) string {
	if first, _, ok := strings.Cut(label, " "); ok && len([]rune(first)) > 1 {
		return first
	}
	return fallback
}

// Prefer an explicit page slug to the hash router used to open the preview.
// Only readable route segments and named navigation parameters become labels.
func routeLabels(route string) (string, string) {
	u, err := url.Parse(route)
	if err != nil {
		return "Screens", "Home"
	}
	var labels []string
	add := func(segment string) {
		if uiSlug.MatchString(segment) {
			if label := uiWords(segment); label != "" {
				labels = append(labels, label)
			}
		}
	}
	addPath := func(path string) {
		path, _, _ = strings.Cut(path, "?")
		parts := strings.Split(strings.Trim(path, "/"), "/")
		// Studio opens a project or repository under /p/<id> or /r/<id>.
		if len(parts) >= 2 && (parts[0] == "p" || parts[0] == "r") {
			parts = parts[2:]
		}
		for _, part := range parts {
			add(strings.TrimSuffix(part, ".html"))
		}
	}
	addPath(u.Path)
	before := len(labels)
	query := u.Query()
	for _, key := range []string{"page", "screen", "view", "section", "tab"} {
		add(query.Get(key))
	}
	if len(labels) == before && strings.HasPrefix(u.Fragment, "/") {
		addPath(u.Fragment)
	}
	if len(labels) == 0 {
		return "Screens", "Home"
	}
	area := "Screens"
	if len(labels) > 1 && len([]rune(labels[0])) > 1 {
		area = labels[0]
	}
	return areaPrefix(labels[0], area), labels[len(labels)-1]
}
