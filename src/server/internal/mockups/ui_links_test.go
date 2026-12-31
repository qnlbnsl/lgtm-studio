package mockups

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
)

func TestUILinkDestination(t *testing.T) {
	const source = "/?page=a&lang=en#/inbox"
	const target = "/?page=b&lang=en#/next"
	for _, tt := range []struct {
		from, want, landed, state string
		ok, limited               bool
	}{
		{source, target, "/?lang=en&page=a#/next", "live", true, true},
		{source, target, "/?page=a&lang=en#/wrong", "live", false, false},
		{source, target, "/other?page=a&lang=en#/next", "live", false, false},
		{source, target, "/?page=a&lang=fr#/next", "live", false, false},
		{source, target, "/?page=c&lang=en#/next", "live", false, false},
		{source, target, target, "live", false, false},
		{source, target, target, "saved", true, false},
		{source, "/?page=dialog&lang=en#/inbox", source, "live", true, true},
		{source, "/?page=dialog&lang=en#/inbox", source, "initial", false, false},
		{"/orders?page=1", "/orders?page=2", "/orders?page=1", "menu", false, false},
		{"/orders?id=1", "/detail?id=2", "/detail?id=1", "live", false, false},
		{"/", "/next", "/next", "live", false, false},
		{"/", "/next", "/next", "saved", true, false},
		{"/", "/", "/", "initial", false, false},
	} {
		start := uiCapture{Landed: tt.from, State: []byte("initial")}
		actual := uiCapture{Landed: tt.landed, State: []byte(tt.state)}
		want := uiDestination{route: tt.want, state: []byte("saved")}
		if ok, limited := linkDestination(start, actual, want, preparedParameters([]string{tt.from, tt.want})); ok != tt.ok || limited != tt.limited {
			t.Errorf("%+v got %v %v", tt, ok, limited)
		}
	}
}

func TestUILostNames(t *testing.T) {
	names := make([]string, 80)
	for i := range names {
		names[i] = strings.Repeat("層", 25)
	}
	notice := lostLinkNotice(names)
	if len(notice) > 1024 || !strings.HasSuffix(notice, " more.") || strings.Count(notice, "層")%25 != 0 {
		t.Fatal(notice)
	}
}

type clickMachine struct {
	mu           sync.Mutex
	active, peak int
	calls        map[string]int
}

func (m *clickMachine) Call(_ context.Context, _ string, r machinecalls.Request) (machinecalls.Result, error) {
	ex := r.Call.GetHttpExchange()
	m.mu.Lock()
	m.calls[ex.LinkClick]++
	m.active++
	m.peak = max(m.peak, m.active)
	m.mu.Unlock()
	time.Sleep(time.Second)
	m.mu.Lock()
	m.active--
	m.mu.Unlock()
	if ex.Capture.Hover != "#ready" || ex.Capture.Focus != "input" || len(ex.Capture.Clicks) != 1 {
		return machinecalls.Result{}, fmt.Errorf("source script changed")
	}
	return machinecalls.Result{
		Reply: &pb.CallReply{Result: &pb.CallReply_HttpExchange{HttpExchange: &pb.HttpResponseHead{Status: 200}}},
		Data:  []byte(`{"landed":"/?page=a#next","state":["live"]}`),
	}, nil
}

func TestUILinkConcurrency(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &clickMachine{calls: map[string]int{}}
		s := New(Options{Machines: m})
		var root clickLayer
		j := &uiJob{prepared: []string{"page"}, destinations: map[string]uiDestination{}, Capture: uiCapture{Landed: "/?page=a#source", State: []byte(`["initial"]`), Script: &pb.UiPageScript{Hover: "#ready", Focus: "input", Clicks: []string{"#open"}}}}
		var ids []string
		for i := range 9 {
			id := fmt.Sprintf("id%d", i)
			ids = append(ids, id)
			root.Children = append(root.Children, clickLayer{Name: "button", Click: fmt.Sprintf("#btn%d", i)})
			if i != 0 {
				j.destinations[id] = uiDestination{route: "/?page=b#next", state: []byte(`["saved"]`)}
			}
		}
		j.Capture.Spec, _ = json.Marshal(root)
		j.Capture.indexLayers(map[string][]string{"button": ids})
		live := j.Capture
		run := func(want bool) {
			t.Helper()
			ok, results, err := s.uiInteractions(t.Context(), j, live, nil)
			if err != nil || ok != want || len(results) != 8 || results[0].AddressOnly != "button #2" {
				t.Fatal(results, err)
			}
			j.previous = results
		}
		run(true)
		run(true)
		if m.peak != 4 || len(m.calls) != 8 || m.calls["#btn0"] != 0 || m.calls["#btn1"] != 1 {
			t.Fatal(m.peak, m.calls)
		}
		j.destinations["id3"] = uiDestination{route: "/?page=c#wrong", state: []byte(`["other"]`)}
		run(false)
		run(false)
		if m.calls["#btn3"] != 3 || m.calls["#btn1"] != 1 || !strings.Contains(j.previous[2].Problem, "button #4") {
			t.Fatal(m.calls, j.previous)
		}
		live.Browser = []byte("different page")
		run(false)
		if m.calls["#btn1"] != 2 {
			t.Fatal("reused a different source", m.calls)
		}
	})
}

func TestUILinkFocusOnly(t *testing.T) {
	start := uiCapture{Landed: "/?page=first", State: []byte(`[["BUTTON","open",null,null,null,null,null,false,false]]`)}
	actual := uiCapture{Landed: start.Landed, State: []byte(`[["BUTTON","open",null,null,null,null,null,false,true]]`)}
	for _, route := range []string{start.Landed, "/?page=second"} {
		if ok, _ := linkDestination(start, actual, uiDestination{route: route, state: actual.State}, []string{"page"}); ok {
			t.Error("focus counted as navigation", route)
		}
	}
}

func TestUIPreparedInventory(t *testing.T) {
	const first = "/?sample=alpha&lang=en#list"
	const second = "/?sample=beta&lang=en#next"
	for _, tc := range []struct {
		third  string
		accept bool
	}{
		{"/?sample=gamma&lang=en#next", true},
		{"/?lang=en#other", false},
		{"/?sample=beta&lang=en#other", false},
		{"/?sample=gamma&sample=delta#other", false},
		{"/different?sample=gamma#other", false},
	} {
		names := preparedParameters([]string{first, second, tc.third})
		if tc.accept && (len(names) != 1 || names[0] != "sample") || !tc.accept && len(names) > 0 {
			t.Errorf("%s: %v", tc.third, names)
		}
	}
}

// One page of an import can have two addresses. That must not end the rule for all others.
func TestUIPreparedPageWithTwoAddresses(t *testing.T) {
	routes := []string{"/?page=signed-out#/home", "/?page=signed-out#/login"}
	for i := range 20 {
		routes = append(routes, "/?page=screen-"+string(rune('a'+i))+"&theme=dark#/home")
	}
	if names := preparedParameters(routes); len(names) != 1 || names[0] != "page" {
		t.Errorf("a repeated page gave %v", names)
	}
	for i := range routes {
		routes[i] = "/?lang=" + []string{"en", "de"}[i%2] + "#/" + string(rune('a'+i))
	}
	if names := preparedParameters(routes); len(names) != 0 {
		t.Errorf("a shared option gave %v", names)
	}
}

func TestUILinkStoredState(t *testing.T) {
	live := uiCapture{Landed: "/terms", State: json.RawMessage(`[["BUTTON","terms-&-conditions",null,null,null,null,null,false,false]]`)}
	data, err := json.Marshal(live)
	if err != nil {
		t.Fatal(err)
	}
	var saved uiCapture
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if string(saved.State) == string(live.State) {
		t.Fatal("missing escaped identifier")
	}
	s := New(Options{})
	if ok, _, err := s.uiInteractions(t.Context(), &uiJob{Capture: saved}, live, nil); err != nil || !ok {
		t.Error("stored controls failed the interaction check", err)
	}
	want := uiDestination{route: live.Landed, state: saved.State}
	from := uiCapture{Landed: "/other", State: json.RawMessage(`[]`)}
	if ok, _ := linkDestination(from, live, want, nil); !ok {
		t.Error("destination failed on escaped identifier")
	}
	from.Landed = live.Landed
	focused := live
	focused.State = json.RawMessage(`[["BUTTON","terms-&-conditions",null,null,null,null,null,false,true]]`)
	if ok, _ := linkDestination(from, focused, want, nil); !ok {
		t.Error("same-route destination failed on escaped identifier")
	}
	if ok, _ := linkDestination(saved, focused, want, nil); ok {
		t.Error("focus alone counted as navigation")
	}
	changed := live
	changed.State = json.RawMessage(`[["BUTTON","terms-and-conditions",null,null,null,null,null,false,false]]`)
	if ok, _, _ := s.uiInteractions(t.Context(), &uiJob{Capture: saved}, changed, nil); ok {
		t.Error("different identifier passed")
	}
}
