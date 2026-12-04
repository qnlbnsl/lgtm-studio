package harnesssettings

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
)

const maxOwnDocumentBytes = 64 << 10

// ImportDocuments gives the import the same global level and document rules as AgentFilesService.
// The parser accepts the caller's byte limit. A reserved key is addressed by its path segments,
// so a tool server with a dot in its name is still a single key.
type ImportDocuments interface {
	GlobalDocument(context.Context, *store.ReadTx, string) (text string, revision uint64, err error)
	ParseDocument(harness, text string, maxBytes int) (map[string]any, error)
	ReservedKey(harness string, path []string) bool
	FormatDocument(harness string, table map[string]any) (string, error)
}

func (s *Service) ReadOwnSettings(ctx context.Context, req *connect.Request[webv1.ReadOwnSettingsRequest]) (*connect.Response[webv1.ReadOwnSettingsResponse], error) {
	harness, machineID := req.Msg.GetHarness(), req.Msg.GetClientId()
	if !selection.SupportedHarness(harness) || machineID == "" || len(machineID) > 128 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("The machine or harness identifier is invalid."))
	}
	documents := s.options.ImportDocuments
	if documents == nil || s.options.Machines == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("The harness settings import is unavailable."))
	}
	result, err := s.options.Machines.Call(ctx, machineID, machinecalls.Request{
		Call: &linkv1.MachineCall{Kind: &linkv1.MachineCall_ReadOwnSettings{
			ReadOwnSettings: &linkv1.ReadOwnSettings{Harness: harness},
		}},
	})
	if err != nil {
		return nil, changeError(err)
	}
	own := result.Reply.GetReadOwnSettings()
	if own == nil || len(own.GetDocument()) > maxOwnDocumentBytes || !utf8.Valid(own.GetDocument()) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("The machine could not provide a valid settings document."))
	}
	source := "settings.json"
	switch harness {
	case "codex":
		source = "config.toml"
	case "cursor":
		source = "cli-config.json"
	}
	// The client reports the file relative to the home folder. The public reply needs only
	// the name under the harness folder.
	relativeSource := "." + harness + "/" + source
	if harness == "antigravity" {
		relativeSource = ".gemini/antigravity-cli/" + source
	}
	if reported := own.GetSource(); reported != source && reported != relativeSource {
		if own.GetFound() || reported != "" {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("The machine reported an unexpected settings file."))
		}
	}
	if !own.GetFound() {
		return connect.NewResponse(&webv1.ReadOwnSettingsResponse{Source: source}), nil
	}
	imported, err := documents.ParseDocument(harness, string(own.GetDocument()), maxOwnDocumentBytes)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("The machine's settings document could not be parsed."))
	}
	leftOut := removeOwnValues(harness, imported, documents.ReservedKey)
	var current string
	var base uint64
	if err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		current, base, err = documents.GlobalDocument(ctx, tx, harness)
		return err
	}); err != nil {
		return nil, changeError(err)
	}
	const maxSavedDocumentBytes = 16 << 10
	global, err := documents.ParseDocument(harness, current, maxSavedDocumentBytes)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("The saved settings could not be read."))
	}
	merged, err := documents.FormatDocument(harness, mergeDocuments(global, imported))
	if err != nil || len(merged) > maxSavedDocumentBytes {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("The merged document must fit in 16,384 bytes."))
	}
	return connect.NewResponse(&webv1.ReadOwnSettingsResponse{
		Found: true, Merged: merged, LeftOut: leftOut, Source: source, BaseRevision: base,
	}), nil
}

func removeOwnValues(harness string, table map[string]any, reserved func(string, []string) bool) []string {
	serversKey := "mcpServers"
	if harness == "codex" {
		serversKey = "mcp_servers"
	}
	var leftOut []string
	var walk func(map[string]any, []string)
	walk = func(values map[string]any, parents []string) {
		stripValues := len(parents) == 1 && parents[0] == "env" ||
			len(parents) == 3 && parents[0] == serversKey && (parents[2] == "env" || parents[2] == "headers")
		for key, value := range values {
			path := append(parents, key)
			nested, object := value.(map[string]any)
			// A malformed environment or header value may itself hold a secret.
			envOrHeaders := len(path) == 1 && key == "env" ||
				len(path) == 3 && path[0] == serversKey && (key == "env" || key == "headers")
			if stripValues || reserved(harness, path) || envOrHeaders && !object {
				delete(values, key)
				leftOut = append(leftOut, strings.Join(path, "."))
			} else if object {
				walk(nested, path)
			}
		}
	}
	walk(table, nil)
	slices.Sort(leftOut)
	return leftOut
}

func mergeDocuments(global, imported map[string]any) map[string]any {
	merged := maps.Clone(global)
	if merged == nil {
		merged = make(map[string]any, len(imported))
	}
	for key, value := range imported {
		if above, ok := merged[key].(map[string]any); ok {
			if below, ok := value.(map[string]any); ok {
				value = mergeDocuments(above, below)
			}
		}
		merged[key] = value
	}
	return merged
}
