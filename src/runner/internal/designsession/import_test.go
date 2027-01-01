package designsession

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRunnerImportDrawing(t *testing.T) {
	dir := os.Getenv("IMPORT_WORKER")
	if dir == "" {
		t.Skip("requires the installed drawing bundle")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	m := New([]string{node, filepath.Join(dir, workerName)})
	defer m.Close()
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
