package mockups

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
)

// nameDrawing keeps display labels separate from the inventory key and the
// saved node ID. Changing a mockup title must not create a second drawing.
func (j *uiJob) nameDrawing(ctx context.Context, q querier, t target, item *uiInventoryItem) error {
	identity := uiIdentity(item.cell, item.SourcePath, item.Name, item.Route)
	j.State = uiWords(item.State)
	if item.Route == "" {
		j.Kind, j.Area, j.Name = "component", "Components", uiWords(item.Name)
		if j.Name == "" {
			j.Name = "Component"
		}
	} else {
		j.Kind = "screen"
		j.Area, j.Screen = routeLabels(item.Route)
		if id, state := item.agreedScreen(); id != "" {
			// Several addresses can show states of one agreed screen.
			j.ScreenID = id
			identity = "screen\x00" + item.cell + "\x00" + id
			if title := uiWords(id); title != "" {
				j.Screen = title
				j.Area = areaPrefix(title, j.Area)
			}
			j.State = uiWords(state)
			mocks, err := selectMock(ctx, q, t.key(), "", 0)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			for _, screen := range mocks.record.GetScreens() {
				if screen.Id == id {
					if title := uiWords(screen.Name); title != "" {
						j.Screen = title
					}
					break
				}
			}
		}
		j.Name = j.Screen
	}
	if j.State == "" || strings.EqualFold(j.State, j.Name) {
		j.State = "Default"
	}
	group := sha256.Sum256([]byte(identity))
	j.GroupKey = hex.EncodeToString(group[:])
	return nil
}

// A route can show more than one agreed screen. Use an explicit state
// mapping to disambiguate, otherwise leave the section with the route.
func (item *uiInventoryItem) agreedScreen() (string, string) {
	var aliases []string
	if item.agreedStates != "" && json.Unmarshal([]byte(item.agreedStates), &aliases) != nil {
		return "", ""
	}
	screens := routeState(item.State, item.screenIDs, aliases).screens
	if len(screens) == 1 {
		for id, state := range screens {
			return id, state
		}
	}
	if len(aliases) == 1 {
		id, _, _ := strings.Cut(aliases[0], "/")
		if state := screens[id]; state != "" {
			return id, state
		}
	}
	return "", ""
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
