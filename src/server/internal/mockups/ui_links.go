package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"unicode"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

type uiDestination struct {
	route string
	state json.RawMessage
	hash  [32]byte
}

type clickLayer struct {
	T, Name, Locator, Of, Click string
	Children                    []clickLayer
}

// A text layer inside a frame inherits the click target of its nearest
// element. Keep repeated names in the same order as the drawing.
func pageClicks(spec json.RawMessage) map[string][]string {
	var page clickLayer
	if json.Unmarshal(spec, &page) != nil {
		return nil
	}
	return page.clicks()
}

func (page clickLayer) clicks() map[string][]string {
	clicks := make(map[string][]string)
	var collect func([]clickLayer, string)
	collect = func(children []clickLayer, parent string) {
		for _, n := range children {
			if n.T == "instance" {
				continue
			}
			click := n.Click
			if click == "" {
				click = parent
			}
			clicks[n.Name] = append(clicks[n.Name], click)
			collect(n.Children, click)
		}
	}
	collect(page.Children, "")
	return clicks
}

// Only successful clicks carry a reusable hash.
type uiLinkCheck struct {
	Hash        string `json:"hash,omitempty"`
	Problem     string `json:"problem,omitempty"`
	AddressOnly string `json:"address_only,omitempty"`
}

// A prepared preview serves named samples at one path. A selector must
// name its own page on nearly every screen of this import, linked or not.
// Numeric pagination and record numbers are not page names.
func preparedParameters(routes []string) []string {
	if len(routes) < 2 {
		return nil
	}
	candidates := map[string]map[string]bool{}
	var path string
	for i, route := range routes {
		u, q := linkAddress(route)
		if u == nil {
			return nil
		}
		if i == 0 {
			path = u.EscapedPath()
			for name := range q {
				if name != "" {
					candidates[name] = map[string]bool{}
				}
			}
		}
		if u.EscapedPath() != path {
			return nil
		}
		for name, seen := range candidates {
			value := q.Get(name)
			if len(q[name]) != 1 || strings.IndexFunc(value, unicode.IsLetter) < 0 {
				delete(candidates, name)
				continue
			}
			seen[value] = true
		}
		if len(candidates) == 0 {
			return nil
		}
	}
	// One prepared page can serve a few screens, such as an old address of
	// the same page. A value that many screens share is an ordinary option.
	maps.DeleteFunc(candidates, func(_ string, seen map[string]bool) bool { return len(seen)*10 < len(routes)*9 })
	return slices.Sorted(maps.Keys(candidates))
}

func linkAddress(route string) (*url.URL, url.Values) {
	u, err := url.Parse(route)
	if err != nil || u.IsAbs() || u.Host != "" || u.Path == "" {
		return nil, nil
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, nil
	}
	return u, q
}

// The last of the nine fields recorded per control by studio.mjs is
// focus-visible. Clicking a dead button can change that field alone.
func sameWithoutFocus(a, b json.RawMessage) bool {
	if bytes.Equal(a, b) {
		return true
	}
	var left, right [][]json.RawMessage
	if json.Unmarshal(a, &left) != nil || json.Unmarshal(b, &right) != nil || len(left) != len(right) {
		return false
	}
	for i, row := range left {
		if len(row) != 9 || len(right[i]) != 9 || !slices.EqualFunc(row[:8], right[i][:8], sameCaptureField) {
			return false
		}
	}
	return true
}

func linkDestination(source, actual uiCapture, want uiDestination, prepared []string) (ok, addressOnly bool) {
	if len(actual.State) == 0 || len(want.state) == 0 {
		return false, false
	}
	same := actual.Landed == source.Landed
	if same && sameWithoutFocus(source.State, actual.State) {
		return false, false
	}
	if actual.Landed == want.route {
		if same {
			return sameWithoutFocus(want.state, actual.State), false
		}
		return sameCaptureField(want.state, actual.State), false
	}
	if len(prepared) == 0 {
		return false, false
	}
	from, a := linkAddress(source.Landed)
	to, b := linkAddress(want.route)
	got, c := linkAddress(actual.Landed)
	if from == nil || to == nil || got == nil {
		return false, false
	}
	ignored := false
	for _, name := range prepared {
		if a.Has(name) && b.Has(name) && !slices.Equal(a[name], b[name]) && slices.Equal(a[name], c[name]) {
			ignored = true
			delete(a, name)
			delete(b, name)
			delete(c, name)
		}
	}
	from.RawQuery, to.RawQuery, got.RawQuery = a.Encode(), b.Encode(), c.Encode()
	if !ignored || got.String() != to.String() || from.String() == to.String() && sameWithoutFocus(source.State, actual.State) {
		return false, false
	}
	return true, true
}

type uiClick struct{ name, locator string }

// Use live positions. A changed count makes the number ambiguous, even
// if a node still occupies the old position. Keep its name for the report.
func (c uiCapture) clickTargets(current map[string][]string) map[string]uiClick {
	targets := make(map[string]uiClick)
	add := func(name string, ids []string) {
		for i, id := range ids {
			click := uiClick{name: name}
			if len(ids) > 1 {
				click.name = fmt.Sprintf("%s #%d", name, i+1)
			}
			if loc := current[name]; len(loc) == len(ids) {
				click.locator = loc[i]
			}
			targets[id] = click
		}
	}
	for name, id := range c.Layers {
		add(name, []string{id})
	}
	for name, ids := range c.Repeated {
		add(name, ids)
	}
	return targets
}

func (s *Service) uiInteractions(ctx context.Context, j *uiJob, live uiCapture, slots chan struct{}) (bool, []uiLinkCheck, error) {
	if live.Landed != j.Capture.Landed || len(j.Capture.State) == 0 || !sameCaptureField(j.Capture.State, live.State) {
		return false, nil, nil
	}
	if len(j.destinations) == 0 {
		return true, nil, nil
	}
	var root clickLayer
	if json.Unmarshal(live.Spec, &root) != nil {
		return false, nil, nil
	}
	targets := j.Capture.clickTargets(root.clicks())
	placed := 0
	var visit func(clickLayer) bool
	visit = func(n clickLayer) bool {
		if n.T == "instance" {
			if placed >= len(j.Capture.Instances) || j.Capture.Instances[placed].Key != n.Of || n.Locator == "" {
				return false
			}
			id := j.Capture.Instances[placed].NodeId
			targets[id] = uiClick{id, n.Locator}
			placed++
		}
		for _, child := range n.Children {
			if !visit(child) {
				return false
			}
		}
		return true
	}
	if !visit(root) || placed != len(j.Capture.Instances) {
		return false, nil, nil
	}
	prior := map[string]uiLinkCheck{}
	for _, r := range j.previous {
		if r.Hash != "" {
			prior[r.Hash] = r
		}
	}
	// Bind each success to the selected launch, saved and live page, source
	// and destination. A new link on this screen need not replay its siblings.
	page, _ := json.Marshal([]any{j.launch, j.prepared, j.Capture.Preview, j.captureHash, sha256.Sum256(live.Spec), sha256.Sum256(live.Browser)})
	ids := slices.Sorted(maps.Keys(j.destinations))
	checks := make([]uiLinkCheck, len(ids))
	if slots == nil {
		slots = make(chan struct{}, 4)
	}
	var wg sync.WaitGroup
	var firstErr error
	var once sync.Once
	for i, id := range ids {
		click, dest := targets[id], j.destinations[id]
		if click.locator == "" {
			if click.name == "" {
				click.name = id
			}
			checks[i].Problem = uiSentence(fmt.Sprintf("Link %q could not be located on %q. Expected %q.", click.name, live.Landed, dest.route))
			continue
		}
		key, _ := json.Marshal([]any{page, id, click.locator, j.Links[id], dest.route, dest.hash})
		sum := sha256.Sum256(key)
		hash := hex.EncodeToString(sum[:])
		if r, ok := prior[hash]; ok {
			checks[i] = r
			continue
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return false, nil, ctx.Err()
		}
		wg.Go(func() {
			defer func() { <-slots }()
			var actual uiCapture
			err := s.uiExchange(ctx, j.machine, &pb.HttpExchange{PreviewId: j.Capture.Preview, ComponentCapture: j.Kind == "component", Capture: j.Capture.Script, LinkClick: click.locator}, []byte{}, &actual)
			if err != nil {
				once.Do(func() {
					if err == errUIOffline || ctx.Err() != nil {
						firstErr = err
						return
					}
					firstErr = flowProblem(uiSentence(fmt.Sprintf("Link %q from %q could not be followed. Expected %q. %s", click.name, live.Landed, dest.route, err)))
				})
				return
			}
			ok, limited := linkDestination(live, actual, dest, j.prepared)
			if !ok {
				checks[i].Problem = uiSentence(fmt.Sprintf("Link %q landed on %q. Expected %q and its recorded state. A click must change the address or state.", click.name, actual.Landed, dest.route))
				return
			}
			checks[i].Hash = hash
			if limited {
				checks[i].AddressOnly = uiSentence(click.name)
			}
		})
	}
	wg.Wait()
	return !slices.ContainsFunc(checks, func(c uiLinkCheck) bool { return c.Hash == "" }), checks, firstErr
}
