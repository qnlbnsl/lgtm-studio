package agents

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// This optional vendor check only tests instruction-file loading in a scratch
// workspace. It does not establish an approved lead or an interactive launch.
// Authentication stays with the installed command; the test never opens, copies,
// or logs credentials, and never logs the command's account or response output.
func TestCursorLiveReadsTheComposedInstructionsFile(t *testing.T) {
	t.Parallel()
	if os.Getenv("LGTM_TEST_CURSOR_LIVE") == "" {
		t.Skip("The live check sends one request to a real model; set LGTM_TEST_CURSOR_LIVE to run it.")
	}
	program, err := exec.LookPath("cursor-agent")
	if err != nil {
		program, err = exec.LookPath("agent")
	}
	if err != nil {
		t.Skip("The live instruction-file check needs an installed Cursor command-line interface.")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	status, err := exec.CommandContext(ctx, program, "status").CombinedOutput()
	if err != nil || !strings.Contains(string(status), "Logged in") {
		t.Skip("The installed Cursor command could not confirm a signed-in account; run cursor-agent status outside the test.")
	}
	var random [16]byte
	rand.Read(random[:])
	marker := "instructions-" + hex.EncodeToString(random[:])
	rules := "For the instructions-file check, reply with exactly " + marker + ".\n"
	source := plantRepository(t, map[string]string{"CLAUDE.md": "Other rules.\n", "AGENTS.md": "@rules.md\n", "rules.md": rules})
	report, approved := readRepositoryFile(source, cursorHarness, [][]byte{sum(rules)})
	if !report.GetGiven() || approved != rules {
		t.Fatal("The live check could not compose the approved repository instructions.")
	}
	workspace := t.TempDir()
	composed := withRepositoryFile("Follow the approved instructions below.", approved)
	if err := os.WriteFile(filepath.Join(workspace, "AGENTS.md"), []byte(composed), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 90*time.Second)
	defer stop()
	// The nonce is only in AGENTS.md, never in the prompt or command arguments.
	// Ask mode keeps this check read-only, and the explicit model disables fast mode.
	command := exec.CommandContext(ctx, program, "--print", "--mode", "ask", "--trust",
		"--model", "gpt-6.2-sol[context=272k,reasoning=medium,fast=false]", "--output-format", "json",
		"Perform the instructions-file check. Do not use tools. Return only its required response.")
	command.Dir = workspace
	output, err := command.Output()
	if err != nil {
		// Status can report a local login whose credentials are no longer usable.
		// Only the vendor's explicit authentication refusal is a signed-out skip.
		if failure, ok := err.(*exec.ExitError); ok && strings.Contains(strings.ToLower(string(failure.Stderr)), "authentication required") {
			t.Skip("Cursor reports a local login, but its read-only request requires authentication; the live instruction-file check needs a usable sign-in.")
		}
		t.Fatalf("The signed-in Cursor instruction-file check failed (%v); vendor output was withheld.", err)
	}
	var response struct {
		Result  string `json:"result"`
		IsError bool   `json:"is_error"`
	}
	if json.Unmarshal(output, &response) != nil || response.IsError || strings.TrimSpace(response.Result) != marker {
		t.Fatal("Cursor did not return the nonce from the composed instructions file; vendor output was withheld.")
	}
}
