package workflow

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"regexp"
	"syscall"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const (
	// ServerFile is the file in the folder of workflow files that replaces the shipped workflow
	// for the whole server.
	ServerFile = "build-loop.json"
	// repositoriesFolder holds one file for each repository whose projects use their own workflow.
	repositoriesFolder = "repositories"
)

// lineNotValid is the one fixed line for an override that is not valid. It names the source and
// never the folder, the file's path or its content.
const lineNotValid = "A workflow file is not valid, so the next workflow in the order of overrides is used."

// repositoryFileID is the form of a repository identifier that may name a file.
var repositoryFileID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// Library finds a project's effective workflow in the shipped file and an optional folder of
// workflow files. It reads the folder again at every call, so a changed file reaches the next
// sprint that is planned.
type Library struct {
	folder string
	log    *slog.Logger
}

// New returns a library. An empty folder means that every project uses the shipped workflow.
func New(folder string, log *slog.Logger) *Library {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Library{folder: folder, log: log}
}

// RepositoryFile returns the name of the file that replaces the workflow for the projects of one
// repository, relative to the folder of workflow files, or false when the identifier cannot name
// a file.
func RepositoryFile(repositoryID string) (string, bool) {
	if !repositoryFileID.MatchString(repositoryID) {
		return "", false
	}
	return path.Join(repositoriesFolder, repositoryID+".json"), true
}

// candidate is a file of the folder that may replace the shipped workflow.
type candidate struct {
	source webv1.WorkflowSource
	file   string
}

// Effective returns the effective workflow of the projects of a repository: the first valid file
// in the order repository, server, shipped. A missing file is passed over quietly. A file that
// is not valid is passed over with a problem that names it and its reason, and one fixed line in
// the log.
func (l *Library) Effective(repositoryID string) Effective {
	var problems []Problem
	if l != nil && l.folder != "" {
		var candidates []candidate
		if file, ok := RepositoryFile(repositoryID); ok {
			candidates = append(candidates, candidate{webv1.WorkflowSource_WORKFLOW_SOURCE_REPOSITORY, file})
		}
		candidates = append(candidates, candidate{webv1.WorkflowSource_WORKFLOW_SOURCE_SERVER, ServerFile})
		for _, candidate := range candidates {
			body, err := l.read(candidate.file)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			var workflow *webv1.Workflow
			if err == nil {
				workflow, err = Parse(body)
			}
			if err != nil {
				l.log.Warn(lineNotValid, "source", candidate.source.String())
				problems = append(problems, Problem{Source: candidate.source, File: candidate.file, Reason: err.Error()})
				continue
			}
			return Effective{
				Workflow: workflow,
				Source:   candidate.source,
				File:     candidate.file,
				Body:     body,
				SHA256:   sha256.Sum256(body),
				Problems: problems,
			}
		}
	}
	effective := Shipped()
	effective.Problems = problems
	return effective
}

var (
	errNotRegular = errors.New("The file is not a regular file that the server can read.")
	errTooLarge   = fmt.Errorf("The file is larger than %d bytes.", MaxFileBytes)
)

// read opens a file inside the folder, refusing a path or a link that leaves it, and reads it
// only when it is a regular file of at most MaxFileBytes. A missing folder or file returns
// fs.ErrNotExist.
func (l *Library) read(name string) ([]byte, error) {
	root, err := os.OpenRoot(l.folder)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fs.ErrNotExist
		}
		return nil, errNotRegular
	}
	defer root.Close()
	// O_NONBLOCK keeps a named pipe in the file's place from blocking the open.
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fs.ErrNotExist
		}
		return nil, errNotRegular
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errNotRegular
	}
	if info.Size() > MaxFileBytes {
		return nil, errTooLarge
	}
	body, err := io.ReadAll(io.LimitReader(file, MaxFileBytes+1))
	if err != nil {
		return nil, errNotRegular
	}
	if len(body) > MaxFileBytes {
		return nil, errTooLarge
	}
	return body, nil
}
