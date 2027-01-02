package designsession

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestRunnerImportDrawing(t *testing.T) {
	dir := os.Getenv("IMPORT_WORKER")
	if dir == "" && len(archive) == 0 {
		t.Skip("requires the drawing bundle")
	}
	m, err := Open(t.Context(), t.TempDir(), func(k string) string {
		if k == "LGTM_OPENPENCIL_WORKER" {
			if dir != "" {
				return filepath.Join(dir, workerName)
			}
			return ""
		}
		return os.Getenv(k)
	})
	if err != nil || m == nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.ImportIssue(); err != nil {
		t.Fatal(err)
	}
	args := []byte(`{"Action":"capture","Check":true,"Jobs":[{"Action":"capture","Kind":"component","Key":"one","Name":"Button","Masters":{},"Links":{},"Capture":{"script":{},"spec":{"t":"frame","name":"Button","x":0,"y":0,"w":40,"h":20,"bg":"#ffaa00","picture":{"x":0,"y":0,"w":40,"h":20,"backdrop":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}}}}]}`)
	result, data, err := m.Import(t.Context(), "a", nil, args, true)
	var r struct {
		Checks []struct {
			Placement bool
			Proof     string
		}
		Drawings []struct{ Node string }
	}
	if err != nil || len(data) == 0 || json.Unmarshal(result, &r) != nil || len(r.Checks) != 1 || !r.Checks[0].Placement || r.Checks[0].Proof == "" {
		t.Fatalf("drawing %v %.300s", err, result)
	}
	prove, _ := json.Marshal(map[string]any{"Action": "prove", "Proofs": map[string]string{r.Drawings[0].Node: r.Checks[0].Proof}})
	for _, key := range []string{"a", "a", "b", "a"} {
		out, d, err := m.Import(t.Context(), key, data, prove, false)
		var check struct{ Unchanged []string }
		if err != nil || d != nil || json.Unmarshal(out, &check) != nil || len(check.Unchanged) != 1 {
			t.Fatal(string(out), err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := m.Import(ctx, "a", data, prove, false); err == nil {
		t.Fatal("accepted cancelled operation")
	}
}

func TestImportSlotWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := New(nil)
		defer m.Close()
		m.importSlot <- struct{}{}
		start := time.Now()
		_, _, err := m.Import(t.Context(), "key", nil, []byte("{}"), false)
		if err != ErrImportWait || time.Since(start) != 5*time.Second {
			t.Fatalf("queue used the worker's five-minute budget: %v %v", time.Since(start), err)
		}
		<-m.importSlot
		if len(m.importSlot) != 0 {
			t.Fatal("leaked slot")
		}
	})
}
