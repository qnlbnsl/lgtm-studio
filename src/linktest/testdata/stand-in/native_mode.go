package main

// The stand-in's part of the paired checks of a change of run mode (item X4 of the interactive
// parity design of 2026-12-04).
//
// A prompt of the interactive program may hold these requests:
//   - "call <tool> <arguments>" calls a tool of LGTM Studio's server with the JSON arguments and
//     appends the answer to native-calls-<session>.jsonl beside the program. A prompt may hold
//     several calls, each ended by a semicolon or by the end of the prompt, and the program makes
//     them in order.
//   - "hold <name>" keeps the turn open, with no Stop hook, until a file of that name appears beside
//     the program, so that a check sees the program at work.
//   - "slow-hook" draws the idle editor and runs the prompt hook two seconds late, as a program whose
//     hook and screen lag, and works two seconds more. A delivery of the keeper that arrives meanwhile
//     is queued, and its prompt hook runs after the late one (findings 2 and 9 of the review of x8).
//   - "drop-once <name>" loses the prompt the first time, as a program that lost its input: no hook
//     runs, no record is written, and a file of that name appears beside the program. The prompt
//     runs as usual once the file is there (finding 4 of the review of x8).
//   - "drop-always" loses the prompt each time, so that a check sees the end of the budget of sends
//     (finding M1 of the second review of x8).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	nativeModeCall = regexp.MustCompile(`call ([a-z_]+) `)
	nativeModeHold = regexp.MustCompile(`hold ([a-z0-9-]+)`)
	nativeModeDrop = regexp.MustCompile(`drop-once ([a-z0-9-]+)`)
	nativeModeSlow = regexp.MustCompile(`slow-hook`)
	nativeModeLose = regexp.MustCompile(`drop-always`)
)

// nativeSlowHook is the delay of the prompt hook of a prompt that holds "slow-hook".
const nativeSlowHook = 2 * time.Second

// nativeDropped says whether the program loses a submitted prompt, and marks that it lost it.
func nativeDropped(dir, text string) bool {
	if nativeModeLose.MatchString(nativeMessage(text)) {
		return true
	}
	found := nativeModeDrop.FindStringSubmatch(nativeMessage(text))
	if found == nil {
		return false
	}
	marker := filepath.Join(dir, found[1])
	if _, err := os.Stat(marker); err == nil {
		return false
	}
	return os.WriteFile(marker, nil, 0o600) == nil
}

// nativeModeAnswer is one line of native-calls-<session>.jsonl.
type nativeModeAnswer struct {
	Tool    string `json:"tool"`
	IsError bool   `json:"is_error"`
	Text    string `json:"text"`
}

// nativeModeCalls returns the tool calls of a prompt in order, each with its JSON arguments. Each
// call names its tool, and one JSON object follows, which a decoder reads whole, so that a
// semicolon or a brace inside a string of the arguments does not end it. A semicolon or the end of
// the prompt follows the object. A call whose arguments are not one such object has no arguments,
// and a decoded object is consumed also when the delimiter after it is wrong.
func nativeModeCalls(text string) []nativeModeRequest {
	var calls []nativeModeRequest
	for rest := text; ; {
		found := nativeModeCall.FindStringSubmatchIndex(rest)
		if found == nil {
			return calls
		}
		call := nativeModeRequest{tool: rest[found[2]:found[3]]}
		rest = rest[found[1]:]
		decoder := json.NewDecoder(strings.NewReader(rest))
		var arguments map[string]any
		if err := decoder.Decode(&arguments); err == nil && arguments != nil {
			// The decoded object is consumed also when no delimiter follows it, so that a text
			// inside its strings is never read as a call of its own.
			after := strings.TrimLeft(rest[decoder.InputOffset():], " \t\r\n")
			if after == "" || strings.HasPrefix(after, ";") {
				call.arguments = arguments
			}
			rest = after
		}
		calls = append(calls, call)
	}
}

// nativeModeRequest is one tool call of a prompt.
type nativeModeRequest struct {
	tool      string
	arguments map[string]any
}

// nativeModeTurn runs the requests of one prompt before the program answers it.
func nativeModeTurn(dir, session string, client *mcpClient, text string) {
	for _, found := range nativeModeCalls(text) {
		if client == nil {
			break
		}
		answer := nativeModeAnswer{Tool: found.tool, IsError: true, Text: "The call failed."}
		if found.arguments != nil {
			reply, err := client.request("tools/call", map[string]any{"name": found.tool, "arguments": found.arguments}, mcpCallLimit)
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
