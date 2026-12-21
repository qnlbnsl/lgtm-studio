package debuglog

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalLogViewScreensAndDoesNotQueueForUpload(t *testing.T) {
	t.Parallel()
	var frames, output bytes.Buffer
	for _, frame := range []Input{
		{Secrets: []string{"fixture-credential"}},
		{Process: pid, Component: "server", Level: "warn", Stream: "stdout", MessageID: sid, Message: "safe event fixture-credential", Final: true},
	} {
		if err := json.NewEncoder(&frames).Encode(frame); err != nil {
			t.Fatal(err)
		}
	}
	if err := RunHelper(context.Background(), HelperConfig{View: true, Session: sid}, &frames, &output); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "fixture-credential") || !strings.Contains(output.String(), "safe event [REDACTED]") {
		t.Fatal(output.String())
	}
	var status HelperStatus
	if err := json.NewDecoder(&output).Decode(&status); err != nil || status.Stats.HighRecords != 0 || status.State != "Local only" {
		t.Fatal(err, status)
	}
}

func TestPairingFileBoundToDestination(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "pair.json")
	if err := WritePairing(file, "127.0.0.1:9000", "pin", "fixture-token"); err != nil {
		t.Fatal(err)
	}
	if err := WritePairing(file, "127.0.0.1:9000", "pin", "changed"); err == nil {
		t.Fatal("overwrote an existing file")
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal(info, err)
	}
	cfg := HelperConfig{PairingFile: file, Destination: "127.0.0.1:9001"}
	if _, err := cfg.pair(); err == nil {
		t.Fatal("accepted a different address")
	}
	cfg.Destination = "127.0.0.1:9000"
	if got, err := cfg.pair(); err != nil || got != "fixture-token" || cfg.Pin != "pin" {
		t.Fatal("pairing failed", err)
	}
}
