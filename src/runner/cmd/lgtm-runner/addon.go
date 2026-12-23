package main

import (
	"context"
	"encoding/json"
	"io"
	"os"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/addonsource"
)

// addonMain downloads a public add-on list or package for the desktop, and prints it as JSON.
// It reads no state folder and holds no credential.
func addonMain(ctx context.Context, args []string, stdout io.Writer) int {
	reply := func(v any, err error) int {
		if err != nil {
			_ = json.NewEncoder(stdout).Encode(map[string]string{"error": err.Error()})
			return 1
		}
		if json.NewEncoder(stdout).Encode(v) != nil {
			return 1
		}
		return 0
	}
	switch {
	case len(args) == 1 && args[0] == "list":
		address := os.Getenv("LGTM_ADDONS_URL")
		if address == "off" {
			return reply(map[string]string{"state": "off"}, nil)
		}
		list, err := addonsource.FetchIndex(ctx, address)
		return reply(map[string]string{"state": "current", "list": string(list)}, err)
	case len(args) == 2 && args[0] == "package":
		return reply(addonsource.Load(ctx, args[1], "", ""))
	case len(args) == 4 && args[0] == "package":
		return reply(addonsource.Load(ctx, args[1], args[2], args[3]))
	}
	return 2
}
