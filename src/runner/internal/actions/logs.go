package actions

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Limits of the logs, from the rule "Logs stay on the machine".
const (
	// LogsFolder is the folder of the client's state folder that holds the logs of the runs.
	LogsFolder = "action-logs"
	// LogLife is how long the client keeps the logs of a run after their last change.
	LogLife = 7 * 24 * time.Hour
	// MaxLogRead is the most bytes of one read of a log.
	MaxLogRead = 262144
	// maxLogBytes bounds the log of one step, so that a step cannot fill the disk. Output above it
	// is left out, with one line that says so.
	maxLogBytes = 64 << 20
)

// The fixed sentences of the reads of a log.
const (
	detailLogGone = "The log of this step is not on the machine."
	detailLogCall = "The call is not valid."
	detailLogRead = "The machine could not read the log."
	logCutLine    = "\n[The log of this step is longer than 64 MiB, and the rest is left out.]\n"
)

// LogsRoot returns the folder of the logs in the client's state folder.
func LogsRoot(stateDir string) string { return filepath.Join(stateDir, LogsFolder) }

// logPath returns the file of one step's log.
func logPath(root, runID string, job, step uint32) string {
	return filepath.Join(root, runID, strconv.FormatUint(uint64(job), 10)+"-"+strconv.FormatUint(uint64(step), 10)+".log")
}

// LogError is the refusal of a read of a log.
type LogError struct {
	Kind   linkv1.CallErrorKind
	Detail string
}

func (e *LogError) Error() string { return e.Detail }

// CallError returns the refusal as the error of a machine call.
func (e *LogError) CallError() *linkv1.CallError {
	return &linkv1.CallError{Kind: e.Kind, Detail: e.Detail}
}

// LogPart is a part of a log: the facts of the whole file, and its bytes from the offset.
type LogPart struct {
	Info *linkv1.FileInfo
	Data []byte
}

// ReadLog reads a part of one step's log, at most 262,144 bytes from the offset. A step whose run
// has a log folder but that wrote nothing yet has an empty log. A run without a folder is gone.
func ReadLog(root string, request *linkv1.ReadActionLog) (*LogPart, error) {
	if !validRunID(request.GetRunId()) || request.GetJob() >= MaxJobs || request.GetStep() >= MaxSteps {
		return nil, &LogError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: detailLogCall}
	}
	length := request.GetLength()
	if length == 0 || length > MaxLogRead {
		length = MaxLogRead
	}
	gone := &LogError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, Detail: detailLogGone}
	folder := filepath.Join(root, request.GetRunId())
	if info, err := os.Lstat(folder); err != nil || !info.IsDir() {
		return nil, gone
	}
	path := logPath(root, request.GetRunId(), request.GetJob(), request.GetStep())
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, gone
	}
	if err != nil {
		return nil, &LogError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: detailLogRead}
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, &LogError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: detailLogRead}
	}
	part := &LogPart{Info: &linkv1.FileInfo{
		Size:       uint64(info.Size()),
		MediaType:  "text/plain; charset=utf-8",
		Kind:       linkv1.FileKind_FILE_KIND_TEXT,
		ReadOnly:   true,
		ModifiedAt: timestamppb.New(info.ModTime()),
	}}
	offset := request.GetOffset()
	if offset >= uint64(info.Size()) {
		return part, nil
	}
	data := make([]byte, min(length, uint64(info.Size())-offset))
	n, err := file.ReadAt(data, int64(offset))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, &LogError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: detailLogRead}
	}
	part.Data = data[:n]
	return part, nil
}

// SweepLogs removes the logs of every run whose newest file changed more than 7 days before now.
func SweepLogs(root string, now time.Time) error {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var failed error
	for _, entry := range entries {
		if !entry.IsDir() || !validRunID(entry.Name()) {
			continue
		}
		folder := filepath.Join(root, entry.Name())
		if newest(folder).Add(LogLife).After(now) {
			continue
		}
		if err := os.RemoveAll(folder); err != nil {
			failed = err
		}
	}
	return failed
}

// newest returns the newest change of a folder and of the files in it.
func newest(folder string) time.Time {
	var latest time.Time
	if info, err := os.Lstat(folder); err == nil {
		latest = info.ModTime()
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return latest
	}
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	return latest
}

// runLogs writes the logs of one run: one file for each planned step.
type runLogs struct {
	mu     sync.Mutex
	folder string
	root   string
	runID  string
	files  map[[2]uint32]*logFile
	active *logFile
	writer *os.File
}

type logFile struct {
	path    string
	written int64
	cut     bool
}

// openLogs makes the log folder of a run with an empty log for each planned step.
func openLogs(root, runID string, plan []*linkv1.ActionJobPlan) (*runLogs, error) {
	folder := filepath.Join(root, runID)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, err
	}
	logs := &runLogs{folder: folder, root: root, runID: runID, files: make(map[[2]uint32]*logFile)}
	for j, job := range plan {
		if err := logs.addJob(j, job); err != nil {
			logs.close()
			return nil, err
		}
	}
	return logs, nil
}

func (l *runLogs) addJob(index int, job *linkv1.ActionJobPlan) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for step := range job.GetSteps() {
		key := [2]uint32{uint32(index), uint32(step)}
		path := logPath(l.root, l.runID, key[0], key[1])
		file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		if err := file.Close(); err != nil {
			return err
		}
		l.files[key] = &logFile{path: path}
	}
	return nil
}

// write appends output to one step's log, within its limit.
func (l *runLogs) write(job, step uint32, data []byte) {
	if l == nil || len(data) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	target := l.files[[2]uint32{job, step}]
	if target == nil || target.cut {
		return
	}
	if target != l.active {
		l.closeWriter()
		file, err := os.OpenFile(target.path, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return
		}
		l.active, l.writer = target, file
	}
	if target.written+int64(len(data)) > maxLogBytes {
		target.cut = true
		data = []byte(logCutLine)
	}
	n, _ := l.writer.Write(data)
	target.written += int64(n)
}

// close closes every log file.
func (l *runLogs) close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closeWriter()
	clear(l.files)
}

func (l *runLogs) closeWriter() {
	if l.writer != nil {
		_ = l.writer.Close()
	}
	l.active, l.writer = nil, nil
}

// validRunID accepts a lowercase universally unique identifier.
func validRunID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return false
			}
		}
	}
	return true
}
