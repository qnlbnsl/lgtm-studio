package designsession

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type observation struct {
	Home  string
	Actor string
	Input string
	Calls int
}

// The test binary doubles as a worker so the tests use real pipes on every OS.
func TestDesignWorker(t *testing.T) {
	if os.Args[len(os.Args)-1] != "design-worker" {
		return
	}
	if os.Getenv("STUDIO_TEST_PRIVATE") != "" || os.Getenv("HOME") != os.Getenv("XDG_CACHE_HOME") {
		os.Exit(2)
	}
	reader, writer := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	var document []byte
	calls := 0
	for {
		var req struct {
			Op, Actor, Tool string
			Document        []byte
			Arguments       map[string]string
			CanSave         bool
		}
		if reader.Decode(&req) != nil {
			os.Exit(0)
		}
		if req.Op == "open" && document == nil {
			document = req.Document
			_ = writer.Encode(response{Result: json.RawMessage("true")})
			continue
		}
		if req.Op != "call" || document == nil || req.Arguments == nil {
			os.Exit(2)
		}
		calls++
		seen := observation{Home: os.Getenv("HOME"), Actor: req.Actor, Input: string(document), Calls: calls}
		result, _ := json.Marshal(seen)
		reply := response{Result: result}
		switch req.Tool {
		case "edit":
			if !req.CanSave {
				os.Exit(2)
			}
			document = []byte(req.Arguments["value"])
			reply.Document = document
		case "blocked":
			document = []byte("pending edit")
			if os.WriteFile("started", nil, 0600) != nil {
				os.Exit(2)
			}
			for {
				if _, err := os.Stat("resume"); err == nil {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			reply.Document = document
		case "broken":
			fmt.Println("{")
			continue
		case "crash":
			os.Exit(2)
		case "read-error":
			_ = writer.Encode(map[string]any{"error": "Layer missing.", "unchanged": true})
			continue
		case "tool-error", "unsupported":
			_ = writer.Encode(map[string]string{"error": req.Tool})
			continue
		case "forbidden":
			reply.Document = []byte("forbidden")
		case "oversize":
			fmt.Println(strings.Repeat("x", maxResult+2048))
			continue
		case "read":
		default:
			os.Exit(2)
		}
		_ = writer.Encode(reply)
	}
}

func testManager(t *testing.T) *Manager {
	t.Helper()
	t.Setenv("STUDIO_TEST_PRIVATE", "must not be inherited")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m := New([]string{exe, "-test.run=^TestDesignWorker$", "--", "design-worker"})
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func read(t *testing.T, m *Manager, key, input string) observation {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	result, updated, err := m.Call(ctx, key, []byte(input), "reader", "read", nil, nil)
	var seen observation
	if err != nil || updated != nil || json.Unmarshal(result, &seen) != nil || seen.Actor != "reader" || seen.Input != input || seen.Home == "" {
		t.Fatalf("read %q got %s, update %q, error %v", key, result, updated, err)
	}
	return seen
}

func baseOf(value string) []byte { sum := sha256.Sum256([]byte(value)); return sum[:] }

func TestWarmEditorFollowsCheckoutBytes(t *testing.T) {
	m := testManager(t)
	first := read(t, m, "a", "initial")
	result, updated, err := m.Call(t.Context(), "a", []byte("initial"), "designer", "edit", json.RawMessage(`{"value":"next"}`), baseOf("initial"))
	var edit observation
	if err != nil || json.Unmarshal(result, &edit) != nil || edit.Home != first.Home || edit.Actor != "designer" || string(updated) != "next" {
		t.Fatalf("edit got %s, %q, %v", result, updated, err)
	}
	next := read(t, m, "a", "next")
	if next.Home != first.Home || next.Calls != 3 {
		t.Fatal("saved snapshot reopened the editor")
	}
	external := read(t, m, "a", "outside edit")
	if external.Home == next.Home || external.Calls != 1 {
		t.Fatal("stale editor survived an external write")
	}
	_, _, err = m.Call(t.Context(), "a", []byte("outside edit"), "designer", "edit", json.RawMessage(`{"value":"rejected"}`), baseOf("outside edit"))
	if err != nil {
		t.Fatal(err)
	}
	if read(t, m, "a", "outside edit").Home == external.Home {
		t.Fatal("rejected write survived in the editor")
	}
}

func waitForPath(t *testing.T, path string, present bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		_, err := os.Stat(path)
		if (present && err == nil) || (!present && errors.Is(err, os.ErrNotExist)) {
			return
		}
	}
	t.Fatalf("timed out waiting for %s, want present %t", path, present)
}

func block(t *testing.T, ctx context.Context, m *Manager, key, home string) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, updated, err := m.Call(ctx, key, []byte("same"), "writer", "blocked", nil, baseOf("same"))
		if err != nil && updated != nil {
			err = errors.New("failed edit returned a snapshot")
		}
		done <- err
	}()
	waitForPath(t, filepath.Join(home, "started"), true)
	return done
}

func TestCancellationIsLimitedToTheActiveCall(t *testing.T) {
	m := testManager(t)
	a := read(t, m, "a", "same")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := block(t, ctx, m, "a", a.Home)
	wait := func(key string) {
		t.Helper()
		limited, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer stop()
		_, _, err := m.Call(limited, key, []byte("same"), "waiting", "read", nil, nil)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("%s did not queue: %v", key, err)
		}
	}
	wait("a") // A second slot is available, but not for this document.
	b := read(t, m, "b", "same")
	second := block(t, t.Context(), m, "b", b.Home)
	wait("c") // Both slots are now busy.
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled edit: %v", err)
	}
	if read(t, m, "a", "same").Home == a.Home {
		t.Fatal("cancelled edit survived")
	}
	if err := os.WriteFile(filepath.Join(b.Home, "resume"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatalf("other actor was interrupted: %v", err)
	}
	if read(t, m, "b", "pending edit").Home != b.Home {
		t.Fatal("other actor lost its editor")
	}
}

func TestErrorsDiscardEditor(t *testing.T) {
	m := testManager(t)
	for _, tool := range []string{"unsupported", "tool-error", "crash", "broken", "forbidden", "oversize"} {
		before := read(t, m, "a", "same")
		result, updated, err := m.Call(t.Context(), "a", []byte("same"), "reader", tool, nil, nil)
		if err == nil || result != nil || updated != nil || errors.Is(err, ErrUnsupported) != (tool == "unsupported") {
			t.Fatalf("%s returned result %s, update %q, error %v", tool, result, updated, err)
		}
		if tool == "unsupported" {
			if read(t, m, "a", "same").Home != before.Home {
				t.Fatal("an unsupported tool evicted the warm editor")
			}
			continue
		}
		waitForPath(t, before.Home, false)
	}
}

func TestEvictAndExpire(t *testing.T) {
	m := testManager(t)
	a, b := read(t, m, "a", "same"), read(t, m, "b", "same")
	if a.Home == b.Home {
		t.Fatal("two documents shared an editor")
	}
	if read(t, m, "a", "same").Home != a.Home {
		t.Fatal("second document evicted first")
	}
	read(t, m, "c", "same")
	waitForPath(t, b.Home, false)
	if read(t, m, "a", "same").Home != a.Home {
		t.Fatal("evicted the most recently used editor")
	}

	expiring := testManager(t)
	expiring.idle = 30 * time.Millisecond
	old := read(t, expiring, "a", "same")
	waitForPath(t, old.Home, false)
	if read(t, expiring, "a", "same").Home == old.Home {
		t.Fatal("expired worker was reused")
	}
}

func TestCloseReapsWorkersAndWakesWaiters(t *testing.T) {
	m := testManager(t)
	a, b := read(t, m, "a", "same"), read(t, m, "b", "same")
	first := block(t, t.Context(), m, "a", a.Home)
	second := make(chan error, 1)
	go func() {
		_, _, err := m.Call(t.Context(), "a", []byte("same"), "waiting", "read", nil, nil)
		second <- err
	}()
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	for _, done := range []<-chan error{first, second} {
		if err := <-done; !errors.Is(err, errClosed) {
			t.Fatalf("closed manager returned %v", err)
		}
	}
	waitForPath(t, a.Home, false)
	waitForPath(t, b.Home, false)
}

func TestReadRefusalRetainsEditor(t *testing.T) {
	m := testManager(t)
	before := read(t, m, "a", "same")
	_, _, err := m.Call(t.Context(), "a", []byte("same"), "reader", "read-error", nil, nil)
	var refusal ToolError
	if !errors.As(err, &refusal) || refusal.Error() != "Layer missing." {
		t.Fatalf("got %v", err)
	}
	if read(t, m, "a", "same").Home != before.Home {
		t.Fatal("read refusal evicted the editor")
	}
}

func TestOnlyIndependentLayerEditsCanAdvanceOneVersion(t *testing.T) {
	t.Parallel()
	s := slot{editor: &worker{}, previous: sha256.Sum256([]byte("first")), actor: "one", layer: "4:2"}
	if !s.independent(s.previous[:], "two", "set_text", json.RawMessage(`{"id":"4:3","text":"Order"}`)) {
		t.Fatal("refused an unrelated edit")
	}
	for _, tc := range []struct {
		actor, tool, args string
		base              []byte
	}{
		{"two", "set_text", `{"id":"4:2"}`, s.previous[:]},
		{"one", "set_fill", `{"id":"4:3"}`, s.previous[:]},
		{"two", "delete_nodes", `{"ids":["4:3"]}`, s.previous[:]},
		{"two", "update_node", `{"id":"4:3"}`, baseOf("unknown")},
		{"two", "update_node", `{"id":"4:3","id":"4:2"}`, s.previous[:]},
	} {
		if s.independent(tc.base, tc.actor, tc.tool, json.RawMessage(tc.args)) {
			t.Fatal(tc)
		}
	}
}
