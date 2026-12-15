package machinecalls

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/addonpkg"
)

// AddonFolder reads, refreshes or creates a package using the selected
// machine's authenticated service stream. The path belongs to that machine.
func (h *Hub) AddonFolder(ctx context.Context, machineID, folder, kind, name string) (*webv1.Manifest, error) {
	if machineID == "" || len(machineID) > 128 || strings.TrimSpace(folder) == "" || len(folder) > 4096 ||
		!utf8.ValidString(folder) || strings.ContainsAny(folder, "\x00\r\n") {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("Choose a machine and a folder for the add-on."))
	}
	if kind != "" && kind != "widget" && kind != "dashboard" {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("Choose a Widget or Dashboard template."))
	}
	if (kind == "" && name != "") || (kind != "" && strings.TrimSpace(name) == "") ||
		!utf8.ValidString(name) || utf8.RuneCountInString(name) > 32 || (kind == "dashboard" && utf8.RuneCountInString(name) > 24) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("Choose a valid name for the add-on template."))
	}
	result, err := h.Call(ctx, machineID, Request{
		Call: &linkv1.MachineCall{Changes: kind != "", Kind: &linkv1.MachineCall_AddonFolder{
			AddonFolder: &linkv1.AddonFolder{Folder: folder, TemplateKind: kind, Name: name},
		}},
		Download: addonpkg.MaxManifest,
	})
	if err != nil {
		return nil, err
	}
	if failure := result.Reply.GetError(); failure != nil {
		// Keep private paths, package values and arbitrary client text off the website.
		switch failure.GetKind() {
		case linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED:
			return nil, connect.NewError(connect.CodeUnimplemented, errors.New("Update the selected client to use folder add-ons."))
		case linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE:
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("Choose an absolute folder outside Studio's private data on the selected machine."))
		case linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY:
			return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("The selected machine is busy. Try again in a moment."))
		}
		if kind != "" {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("The template could not be created. Choose a new or empty writable folder on the selected machine."))
		}
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("Check that the selected machine can read the folder and that it contains a valid addon.json."))
	}
	meta := result.Reply.GetAddonFolder()
	if meta == nil || result.EndError != nil || result.ExitCode != nil || len(result.Data) == 0 || meta.GetSize() != uint64(len(result.Data)) {
		return nil, connect.NewError(connect.CodeDataLoss, errors.New("The machine did not send the complete add-on manifest."))
	}
	manifest, err := addonpkg.Parse(result.Data)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("The selected machine returned an invalid add-on manifest."))
	}
	return manifest, nil
}
