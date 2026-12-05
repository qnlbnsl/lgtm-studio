package main

// The stand-in's part of the paired checks of a change of run mode (item X4 of the interactive
// parity design of 2026-12-04).
//
// A prompt of the interactive program may hold two requests:
//   - "call <tool> <arguments>" calls a tool of LGTM Studio's server with the JSON arguments and
//     appends the answer to native-calls-<session>.jsonl beside the program.
//   - "hold <name>" keeps the turn open, with no Stop hook, until a file of that name appears beside
//     the program, so that a check sees the program at work.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

var (
	nativeModeCall = regexp.MustCompile(`call ([a-z_]+) (\{.*\})`)
	nativeModeHold = regexp.MustCompile(`hold ([a-z0-9-]+)`)
)

// nativeModeAnswer is one line of native-calls-<session>.jsonl.
type nativeModeAnswer struct {
	Tool    string `json:"tool"`
	IsError bool   `json:"is_error"`
	Text    string `json:"text"`
}

// nativeModeTurn runs the requests of one prompt before the program answers it.
func nativeModeTurn(dir, session string, client *mcpClient, text string) {
	if found := nativeModeCall.FindStringSubmatch(text); found != nil && client != nil {
		answer := nativeModeAnswer{Tool: found[1], IsError: true, Text: "The call failed."}
		var arguments map[string]any
		if json.Unmarshal([]byte(found[2]), &arguments) == nil {
			reply, err := client.request("tools/call", map[string]any{"name": found[1], "arguments": arguments}, mcpCallLimit)
			if err == nil && reply.Error == nil {
				answer.IsError, answer.Text = mcpIsError(reply.Result), mcpText(reply.Result)
			}
		}
		if line, err := json.Marshal(answer); err == nil {
			if file, err := os.OpenFile(filepath.Join(dir, "native-calls-"+session+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
				_, _ = file.Write(append(line, '\n'))
				_ = file.Close()
			}
		}
	}
	if found := nativeModeHold.FindStringSubmatch(text); found != nil {
		for {
			if _, err := os.Stat(filepath.Join(dir, found[1])); err == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}
