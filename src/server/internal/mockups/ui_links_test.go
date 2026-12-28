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
		{"/", "/next", "/next", "live", false, false},
		{"/", "/next", "/next", "saved", true, false},
		{"/", "/", "/", "initial", false, false},
	} {
		start := uiCapture{Landed: tt.from, State: []byte("initial")}
		actual := uiCapture{Landed: tt.landed, State: []byte(tt.state)}
		want := uiDestination{route: tt.want, state: []byte("saved")}
		if ok, limited := linkDestination(start, actual, want); ok != tt.ok || limited != tt.limited {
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
		j := &uiJob{destinations: map[string]uiDestination{}, Capture: uiCapture{Landed: "/?page=a#source", State: []byte(`["initial"]`), Script: &pb.UiPageScript{Hover: "#ready", Focus: "input", Clicks: []string{"#open"}}}}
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
