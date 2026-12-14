package workflow

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
)

const (
	// RepositoryFolder is the folder of a repository's override in its main checkout.
	RepositoryFolder = ".lgtm"
	// OverrideFile is the name of an override's file in its folder: the owner's folder of
	// overrides for the service's override, and RepositoryFolder for a repository's.
	OverrideFile = ServerFile
	// repositoryOverrideFile names a repository's override relative to its main checkout. It is
	// the label of the scope in GetWorkflowResponse.file.
	repositoryOverrideFile = RepositoryFolder + "/" + OverrideFile
)

// The fixed sentences of the overrides.
const (
	sentenceInvalidRequest   = "The request is not valid."
	sentenceNotValid         = "The workflow is not valid."
	sentenceChanged          = "The workflow changed since you opened it."
	sentenceShippedReadOnly  = "The default workflow is read-only."
	sentenceNoOverride       = "The workflow was not found."
	sentenceVersionGone      = "That version is no longer kept."
	sentenceNoFolder         = "No folder of workflow overrides is set."
	sentenceFolderReadOnly   = "The folder of workflow overrides cannot be written."
	sentenceNoRepository     = "The repository was not found."
	sentenceNeedCheckout     = "Choose a repository checkout for the workflow."
	sentenceMainReadOnly     = "The main checkout is read-only here."
	sentenceMachineBusy      = "The machine is busy."
	sentenceMachineFailed    = "The machine could not complete the call."
	sentenceOverrideTooLarge = "The workflow file is larger than the server reads."
)

func refuse(code connect.Code, sentence string) error {
	return connect.NewError(code, errors.New(sentence))
}

// Machines sends machine calls on the service streams. The hub of service streams implements it.
type Machines interface {
	Call(ctx context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error)
	Online(machineID string) bool
}

// CallIDs gives each changing call the identifier of its receipt under its request key.
// machinecalls.Receipts implements it.
type CallIDs interface {
	CallID(ctx context.Context, header http.Header, procedure string, request proto.Message) (string, error)
}

// Marshal writes a workflow as the JSON of a workflow file.
func Marshal(w *webv1.Workflow) ([]byte, error) {
	body, err := protojson.MarshalOptions{Multiline: true, Indent: "  "}.Marshal(w)
	if err != nil {
		return nil, err
	}
	return append(body, '\n'), nil
}

// place is the scope of an override: the service's, or one repository's.
type place struct {
	scope        webv1.WorkflowScope
	repositoryID string
	folder       string
}

// column is the scope's word in the overrides' tables.
func (p place) column() string {
	if p.scope == webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY {
		return "repository"
	}
	return "service"
}

// label names the override's file, relative to its folder for the service and to the main
// checkout for a repository.
func (p place) label() string {
	if p.scope == webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY {
		return repositoryOverrideFile
	}
	return OverrideFile
}

// placeOf reads the scope of a request. The shipped workflow has no place.
func placeOf(scope webv1.WorkflowScope, repositoryID *string) (place, error) {
	switch scope {
	case webv1.WorkflowScope_WORKFLOW_SCOPE_SERVICE:
		if repositoryID != nil {
			return place{}, refuse(connect.CodeInvalidArgument, sentenceInvalidRequest)
		}
		return place{scope: scope}, nil
	case webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY:
		if repositoryID == nil || !repositoryFileID.MatchString(*repositoryID) {
			return place{}, refuse(connect.CodeInvalidArgument, sentenceInvalidRequest)
		}
		return place{scope: scope, repositoryID: *repositoryID}, nil
	case webv1.WorkflowScope_WORKFLOW_SCOPE_SHIPPED:
		return place{}, refuse(connect.CodeInvalidArgument, sentenceShippedReadOnly)
	}
	return place{}, refuse(connect.CodeInvalidArgument, sentenceInvalidRequest)
}

// files reads and writes the files of one override's folder. A name is relative to the folder and
// uses "/".
type files interface {
	// read returns a file of at most MaxFileBytes, or fs.ErrNotExist.
	read(ctx context.Context, name string) ([]byte, error)
	// write replaces or creates a file, and the folders it needs.
	write(ctx context.Context, name string, body []byte) error
	// remove removes a file. A missing file is no error.
	remove(ctx context.Context, name string) error
	// list returns the names of the files of a folder. A missing folder has none.
	list(ctx context.Context, folder string) ([]string, error)
}

// folderFiles are the files of the owner's folder of overrides, on the machine that hosts the
// server. The server reads and writes them itself, and never follows a link out of the folder.
type folderFiles struct {
	dir string
}

func (f folderFiles) read(_ context.Context, name string) ([]byte, error) {
	body, err := (&Library{folder: f.dir}).read(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fs.ErrNotExist
	}
	if err != nil {
		return nil, refuse(connect.CodeFailedPrecondition, sentenceOverrideTooLarge)
	}
	return body, nil
}

func (f folderFiles) write(_ context.Context, name string, body []byte) error {
	if err := os.MkdirAll(f.dir, 0o755); err != nil {
		return folderError()
	}
	root, err := os.OpenRoot(f.dir)
	if err != nil {
		return folderError()
	}
	defer root.Close()
	folder := path.Dir(name)
	if folder != "." {
		if err := root.MkdirAll(folder, 0o755); err != nil {
			return folderError()
		}
	}
	var suffix [8]byte
	_, _ = rand.Read(suffix[:])
	temp := path.Join(folder, ".lgtm-save-"+hex.EncodeToString(suffix[:])+"-"+path.Base(name))
	file, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return folderError()
	}
	if _, err := file.Write(body); err != nil {
		_ = file.Close()
		_ = root.Remove(temp)
		return folderError()
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = root.Remove(temp)
		return folderError()
	}
	if err := file.Close(); err != nil {
		_ = root.Remove(temp)
		return folderError()
	}
	if err := root.Rename(temp, name); err != nil {
		_ = root.Remove(temp)
		return folderError()
	}
	if dir, err := root.Open(folder); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

func (f folderFiles) remove(_ context.Context, name string) error {
	root, err := os.OpenRoot(f.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return folderError()
	}
	defer root.Close()
	if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return folderError()
	}
	return nil
}

func (f folderFiles) list(_ context.Context, folder string) ([]string, error) {
	root, err := os.OpenRoot(f.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, folderError()
	}
	defer root.Close()
	dir, err := root.OpenFile(folder, os.O_RDONLY|platform.Directory, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, folderError()
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, folderError()
	}
	var names []string
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// folderError is the one refusal of a folder that the server cannot change, such as a read-only
// bind of the stack. It never names the folder.
func folderError() error {
	return refuse(connect.CodeFailedPrecondition, sentenceFolderReadOnly)
}

// machineFiles are the files of the .lgtm folder of a repository's main checkout, read and written
// through its machine's service stream. The machine checks each path again.
type machineFiles struct {
	machines  Machines
	machineID string
	checkout  string
	pinned    bool
}

const checkoutKeySize = 2 * sha256.Size

func (m machineFiles) checkoutKey() string {
	key := sha256.Sum256([]byte(m.machineID + "\x00" + m.checkout))
	return hex.EncodeToString(key[:])
}

func (m machineFiles) at(name string) string { return RepositoryFolder + "/" + name }

// call sends one machine call and returns its reply. The error arm comes back as a *callFailure.
func (m machineFiles) call(ctx context.Context, changes bool, upload []byte, download int, kind func(*linkv1.MachineCall)) (machinecalls.Result, error) {
	msg := &linkv1.MachineCall{CheckoutPath: m.checkout, Changes: changes}
	kind(msg)
	result, err := m.machines.Call(ctx, m.machineID, machinecalls.Request{Call: msg, Upload: upload, Download: download})
	if err != nil {
		var ce *connect.Error
		if errors.As(err, &ce) {
			return machinecalls.Result{}, ce
		}
		if public := publicerr.Of(err); public != nil {
			return machinecalls.Result{}, public
		}
		return machinecalls.Result{}, refuse(connect.CodeUnavailable, sentenceMachineFailed)
	}
	if failure := result.Reply.GetError(); failure != nil {
		return machinecalls.Result{}, &callFailure{failure}
	}
	if result.EndError != nil {
		return machinecalls.Result{}, &callFailure{result.EndError}
	}
	return result, nil
}

// callFailure is the error arm of a machine's reply.
type callFailure struct{ failure *linkv1.CallError }

func (c *callFailure) Error() string { return c.failure.GetKind().String() }

// kindOf returns the kind of a machine's refusal, or UNSPECIFIED for another error.
func kindOf(err error) linkv1.CallErrorKind {
	var c *callFailure
	if errors.As(err, &c) {
		return c.failure.GetKind()
	}
	return linkv1.CallErrorKind_CALL_ERROR_KIND_UNSPECIFIED
}

// publicError maps a machine's refusal to the website's code and sentence. Other errors pass.
func publicError(err error) error {
	var c *callFailure
	if !errors.As(err, &c) {
		return err
	}
	switch c.failure.GetKind() {
	case linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND:
		return refuse(connect.CodeNotFound, sentenceNoRepository)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_READ_ONLY:
		return refuse(connect.CodeFailedPrecondition, sentenceMainReadOnly)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED, linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS:
		return refuse(connect.CodeAborted, sentenceChanged)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE:
		return refuse(connect.CodeFailedPrecondition, sentenceOverrideTooLarge)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY:
		return refuse(connect.CodeResourceExhausted, sentenceMachineBusy)
	}
	return refuse(connect.CodeInternal, sentenceMachineFailed)
}

func (m machineFiles) read(ctx context.Context, name string) ([]byte, error) {
	result, err := m.call(ctx, false, nil, MaxFileBytes+1, func(msg *linkv1.MachineCall) {
		msg.Kind = &linkv1.MachineCall_ReadFile{ReadFile: &linkv1.ReadFile{Path: m.at(name), Length: MaxFileBytes + 1}}
	})
	if kindOf(err) == linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		return nil, fs.ErrNotExist
	}
	if err != nil {
		return nil, publicError(err)
	}
	info := result.Reply.GetReadFile()
	if info == nil {
		return nil, refuse(connect.CodeInternal, sentenceMachineFailed)
	}
	if info.GetSize() > MaxFileBytes || len(result.Data) > MaxFileBytes {
		return nil, refuse(connect.CodeFailedPrecondition, sentenceOverrideTooLarge)
	}
	return result.Data, nil
}

// write makes the folders of the file, creates the file when it is missing, and replaces its
// content. The machine writes a file only over the content whose SHA-256 the call names.
func (m machineFiles) write(ctx context.Context, name string, body []byte) error {
	folders := []string{RepositoryFolder}
	if dir := path.Dir(name); dir != "." {
		folders = append(folders, m.at(dir))
	}
	for _, folder := range folders {
		_, err := m.call(ctx, true, nil, 0, func(msg *linkv1.MachineCall) {
			msg.Kind = &linkv1.MachineCall_CreateEntry{CreateEntry: &linkv1.CreateEntry{Path: folder, Kind: linkv1.EntryKind_ENTRY_KIND_FOLDER}}
		})
		if err != nil && kindOf(err) != linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS {
			return publicError(err)
		}
	}
	// The SHA-256 of the whole file comes with a read of its first byte.
	result, err := m.call(ctx, false, nil, 1, func(msg *linkv1.MachineCall) {
		msg.Kind = &linkv1.MachineCall_ReadFile{ReadFile: &linkv1.ReadFile{Path: m.at(name), Length: 1}}
	})
	var base []byte
	switch {
	case kindOf(err) == linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND:
		_, err := m.call(ctx, true, nil, 0, func(msg *linkv1.MachineCall) {
			msg.Kind = &linkv1.MachineCall_CreateEntry{CreateEntry: &linkv1.CreateEntry{Path: m.at(name), Kind: linkv1.EntryKind_ENTRY_KIND_FILE}}
		})
		if err != nil {
			return publicError(err)
		}
		empty := sha256.Sum256(nil)
		base = empty[:]
	case err != nil:
		return publicError(err)
	default:
		base = result.Reply.GetReadFile().GetSha256()
	}
	written, err := m.call(ctx, true, body, 0, func(msg *linkv1.MachineCall) {
		msg.Kind = &linkv1.MachineCall_WriteFile{WriteFile: &linkv1.WriteFile{Path: m.at(name), BaseSha256: base, Size: uint64(len(body))}}
	})
	if err != nil {
		return publicError(err)
	}
	if written.Reply.GetWriteFile() == nil {
		return refuse(connect.CodeInternal, sentenceMachineFailed)
	}
	return nil
}

func (m machineFiles) remove(ctx context.Context, name string) error {
	_, err := m.call(ctx, true, nil, 0, func(msg *linkv1.MachineCall) {
		msg.Kind = &linkv1.MachineCall_DeleteEntry{DeleteEntry: &linkv1.DeleteEntry{Path: m.at(name)}}
	})
	if err != nil && kindOf(err) != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		return publicError(err)
	}
	return nil
}

func (m machineFiles) list(ctx context.Context, folder string) ([]string, error) {
	result, err := m.call(ctx, false, nil, 0, func(msg *linkv1.MachineCall) {
		msg.Kind = &linkv1.MachineCall_ListFolder{ListFolder: &linkv1.ListFolder{Path: m.at(folder)}}
	})
	if kindOf(err) == linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		return nil, nil
	}
	if err != nil {
		return nil, publicError(err)
	}
	var names []string
	for _, entry := range result.Reply.GetListFolder().GetEntries() {
		if entry.GetKind() == linkv1.EntryKind_ENTRY_KIND_FILE {
			names = append(names, entry.GetName())
		}
	}
	return names, nil
}
