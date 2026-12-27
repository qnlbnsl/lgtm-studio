package workflow

import (
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"net/http"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
)

// RepositoryFolder is the folder of a repository's definitions.
const RepositoryFolder = ".lgtm"

const sentenceTooMany = "The repository has too many definitions."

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

// machineFiles are the files of the .lgtm folder of a repository's main checkout, read and written
// through its machine's service stream. The machine checks each path again.
type machineFiles struct {
	machines  Machines
	machineID string
	checkout  string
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
		return refuse(connect.CodeAborted, sentenceChanged+machinecalls.KeptFile(c.failure))
	case linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE:
		return refuse(connect.CodeFailedPrecondition, sentenceTooLarge)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY:
		return refuse(connect.CodeResourceExhausted, sentenceMachineBusy)
	}
	return refuse(connect.CodeInternal, sentenceMachineFailed)
}

// head returns the commit that the main checkout is at.
func (m machineFiles) head(ctx context.Context) (string, error) {
	result, err := m.call(ctx, false, nil, 0, func(msg *linkv1.MachineCall) {
		msg.Kind = &linkv1.MachineCall_GitStatus{GitStatus: &linkv1.GitStatus{}}
	})
	if err != nil {
		return "", publicError(err)
	}
	return result.Reply.GetGitStatus().GetHead(), nil
}

// names returns the entries of one kind of a folder at a commit. A missing folder has none.
func (m machineFiles) names(ctx context.Context, commit, folder string, kind linkv1.EntryKind) ([]string, error) {
	result, err := m.call(ctx, false, nil, 0, func(msg *linkv1.MachineCall) {
		msg.Kind = &linkv1.MachineCall_ListFolder{ListFolder: &linkv1.ListFolder{Path: m.at(folder), Commit: proto.String(commit)}}
	})
	if kindOf(err) == linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		return nil, nil
	}
	if err != nil {
		return nil, publicError(err)
	}
	var names []string
	for _, entry := range result.Reply.GetListFolder().GetEntries() {
		if entry.GetKind() == kind {
			names = append(names, entry.GetName())
		}
	}
	return names, nil
}

// maxRepositoryDefinitions bounds the definitions of one kind that are read from a repository.
const maxRepositoryDefinitions = 128

// definitions reads every profile and workflow of the repository together at one commit. A file that
// is not valid is in the list with its reason and without content.
func (m machineFiles) definitions(ctx context.Context, commit string) ([]repositoryDefinition, []string, error) {
	var list []repositoryDefinition
	var problems []string
	invalid := func(kind, id, problem string) {
		problems = append(problems, problem)
		list = append(list, repositoryDefinition{kind: kind, id: id, problem: problem})
	}
	folders, err := m.names(ctx, commit, "agents", linkv1.EntryKind_ENTRY_KIND_FOLDER)
	if err != nil {
		return nil, nil, err
	}
	files, err := m.names(ctx, commit, "workflows", linkv1.EntryKind_ENTRY_KIND_FILE)
	if err != nil {
		return nil, nil, err
	}
	if len(folders) > maxRepositoryDefinitions || len(files) > maxRepositoryDefinitions {
		return nil, nil, refuse(connect.CodeFailedPrecondition, sentenceTooMany)
	}
	for _, id := range folders {
		place := m.at("agents/" + id)
		if !definitionID.MatchString(id) {
			problems = append(problems, place+": the folder's name is no identifier.")
			continue
		}
		if (definitionKey{kind: "agent", scope: "repository", id: id}).ownsNoRepository() {
			invalid("agent", id, place+": "+sentenceOwnsNoRepository)
			continue
		}
		manifest, err := m.readAt(ctx, commit, "agents/"+id+"/agent.yaml")
		var prompt []byte
		if err == nil {
			prompt, err = m.readAt(ctx, commit, "agents/"+id+"/prompt.md")
		}
		if errors.Is(err, fs.ErrNotExist) {
			invalid("agent", id, place+": agent.yaml or prompt.md is missing.")
			continue
		}
		if errors.Is(err, errTooLarge) {
			invalid("agent", id, place+": "+sentenceTooLarge)
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		profile, err := ParseProfileFiles(id, manifest, prompt)
		if err != nil {
			invalid("agent", id, place+": "+err.Error())
			continue
		}
		list = append(list, repositoryDefinition{kind: "agent", id: id, profile: profile,
			files: []repositoryFile{{"agents/" + id + "/agent.yaml", manifest}, {"agents/" + id + "/prompt.md", prompt}}})
	}
	for _, name := range files {
		id, ok := strings.CutSuffix(name, ".json")
		if !ok {
			continue
		}
		place := m.at("workflows/" + name)
		body, err := m.readAt(ctx, commit, "workflows/"+name)
		if errors.Is(err, errTooLarge) {
			invalid("workflow", id, place+": "+sentenceTooLarge)
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		w, err := Parse(body)
		if err == nil && w.GetId() != id {
			err = errors.New("The workflow's identifier is not the file's name.")
		}
		if err != nil {
			invalid("workflow", id, place+": "+err.Error())
			continue
		}
		list = append(list, repositoryDefinition{kind: "workflow", id: id, workflow: w, files: []repositoryFile{{"workflows/" + name, body}}})
	}
	return list, problems, nil
}

var errTooLarge = refuse(connect.CodeFailedPrecondition, sentenceTooLarge)

// readAt returns a file at a commit, or fs.ErrNotExist. Without a commit it reads the checkout's file.
func (m machineFiles) readAt(ctx context.Context, commit, name string) ([]byte, error) {
	result, err := m.call(ctx, false, nil, MaxFileBytes+1, func(msg *linkv1.MachineCall) {
		read := &linkv1.ReadFile{Path: m.at(name), Length: MaxFileBytes + 1}
		if commit != "" {
			read.Commit = proto.String(commit)
		}
		msg.Kind = &linkv1.MachineCall_ReadFile{ReadFile: read}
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
		return nil, errTooLarge
	}
	return append([]byte{}, result.Data...), nil
}

// write makes the folders of the file and writes its content. The machine writes a file only over the
// content before, which is nil for a missing file.
func (m machineFiles) write(ctx context.Context, name string, body, before []byte) error {
	folders := []string{RepositoryFolder}
	for i, r := range name {
		if r == '/' {
			folders = append(folders, m.at(name[:i]))
		}
	}
	for _, folder := range folders {
		_, err := m.call(ctx, true, nil, 0, func(msg *linkv1.MachineCall) {
			msg.Kind = &linkv1.MachineCall_CreateEntry{CreateEntry: &linkv1.CreateEntry{Path: folder, Kind: linkv1.EntryKind_ENTRY_KIND_FOLDER}}
		})
		if err != nil && kindOf(err) != linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS {
			return err
		}
	}
	var base []byte
	if before != nil {
		sum := sha256.Sum256(before)
		base = sum[:]
	}
	written, err := m.call(ctx, true, body, 0, func(msg *linkv1.MachineCall) {
		msg.Kind = &linkv1.MachineCall_WriteFile{WriteFile: &linkv1.WriteFile{Path: m.at(name), BaseSha256: base, Size: uint64(len(body))}}
	})
	if err != nil {
		return err
	}
	if written.Reply.GetWriteFile() == nil {
		return refuse(connect.CodeInternal, sentenceMachineFailed)
	}
	return nil
}
