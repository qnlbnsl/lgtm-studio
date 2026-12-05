// Command screenreplay feeds a recording of a check into LGTM Studio's own screen reader and
// prints each change of what its rules observe.
//
// Usage: screenreplay <run folder> [<bytes file name>]
//
// run.sh builds it in a temporary module beside an unchanged copy of src/client/internal/screen, so
// the repository's root module does not build it.

//go:build ignore

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"realcheck/screenreplay/screen"
)

type entry struct {
	T      float64 `json:"t"`
	Kind   string  `json:"kind"`
	Offset int     `json:"offset"`
	Length int     `json:"length"`
	Cols   int     `json:"cols"`
	Rows   int     `json:"rows"`
	Data   string  `json:"data"`
	Note   string  `json:"note"`
	Name   string  `json:"name"`
	Bytes  string  `json:"bytes"`
}

func main() {
	run := os.Args[1]
	name := "term.bytes"
	if len(os.Args) > 2 {
		name = os.Args[2]
	}
	data, err := os.ReadFile(filepath.Join(run, name))
	if err != nil {
		panic(err)
	}
	file, err := os.Open(filepath.Join(run, "timeline.jsonl"))
	if err != nil {
		panic(err)
	}
	defer file.Close()
	rules := screen.ForHarness("claude")
	drawn := screen.New(120, 40)
	states := []string{"unknown", "working", "waiting", "idle"}
	inputs := []string{"unseen", "occupied", "empty"}
	last := ""
	var start float64
	active := name == "term.bytes"
	lines := bufio.NewScanner(file)
	lines.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for lines.Scan() {
		var e entry
		if json.Unmarshal(lines.Bytes(), &e) != nil {
			continue
		}
		if start == 0 {
			start = e.T
		}
		switch e.Kind {
		case "start":
			active = e.Bytes == name
		case "out":
			if !active || e.Offset+e.Length > len(data) {
				continue
			}
			drawn.Feed(data[e.Offset : e.Offset+e.Length])
			o := rules.Read(drawn)
			dialog := strings.ReplaceAll(o.Dialog, "\n", " / ")
			if len(dialog) > 90 {
				dialog = dialog[:90] + "..."
			}
			now := fmt.Sprintf("state=%s input=%s blank=%v overlay=%v dialog=%q", states[o.State], inputs[o.Input], o.BlankDraft, o.Overlay, dialog)
			if now != last {
				fmt.Printf("%8.2f  %s\n", e.T-start, now)
				last = now
			}
		case "resize":
			if active {
				drawn.Resize(e.Cols, e.Rows)
			}
		case "keys":
			if active {
				fmt.Printf("%8.2f  KEYS %q %s\n", e.T-start, e.Data, e.Note)
			}
		case "screen":
			if active {
				fmt.Printf("%8.2f  SNAP %s\n", e.T-start, e.Name)
				if os.Getenv("REAL_CHECK_LINES") != "" {
					for _, line := range drawn.Lines(14) {
						fmt.Printf("          | %s\n", line)
					}
				}
			}
		}
	}
}
