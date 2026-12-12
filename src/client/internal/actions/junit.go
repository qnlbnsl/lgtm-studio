package actions

import (
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Limits of the test counts, from the rule "Test counts come from JUnit reports".
const (
	// maxReportBytes is the most bytes of reports that one run reads.
	maxReportBytes = 20 << 20
	// maxFailures is the most failed tests that a run keeps.
	maxFailures = 50
	// maxFailureName bounds the name and the file of a failed test.
	maxFailureName = 512
	// maxFailureMessage bounds the message of a failed test.
	maxFailureMessage = 1024
)

// Counts gathers the test counts of a run from the JUnit reports of its jobs. Each report file is
// counted once, after the job that wrote it.
type Counts struct {
	folder string
	read   int64
	seen   map[string]bool
	found  bool
	counts linkv1.TestCounts
}

// NewCounts returns the counts of the reports in folder.
func NewCounts(folder string) *Counts {
	return &Counts{folder: folder, seen: make(map[string]bool)}
}

// Gather reads every report under the folder that it has not read yet, within the run's budget of
// 20 MiB. A file that is not a JUnit report counts nothing.
func (c *Counts) Gather() {
	// A running step can replace a report or a parent folder while the client
	// reads it. Keep every lookup inside the run's scratch folder.
	root, err := os.OpenRoot(filepath.Dir(c.folder))
	if err != nil {
		return
	}
	defer root.Close()
	folder := filepath.Base(c.folder)
	var files []string
	_ = fs.WalkDir(root.FS(), folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.Type().IsRegular() && strings.EqualFold(filepath.Ext(path), ".xml") && !c.seen[path] {
			files = append(files, path)
		}
		return nil
	})
	sort.Strings(files)
	for _, path := range files {
		c.seen[path] = true
		info, err := root.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if c.read+info.Size() > maxReportBytes {
			continue
		}
		c.read += info.Size()
		relative, err := filepath.Rel(folder, path)
		if err != nil {
			relative = filepath.Base(path)
		}
		c.readReport(root, path, filepath.ToSlash(relative))
	}
}

// Tests returns the counts, or nil when no report was found.
func (c *Counts) Tests() *linkv1.TestCounts {
	if !c.found {
		return nil
	}
	out := &linkv1.TestCounts{Passed: c.counts.Passed, Failed: c.counts.Failed, Skipped: c.counts.Skipped}
	out.Failures = append(out.Failures, c.counts.Failures...)
	return out
}

// readReport counts the test cases of one report. A test case with a failure or an error failed, one
// marked skipped was skipped, and every other passed.
func (c *Counts) readReport(root *os.Root, path, relative string) {
	file, err := root.Open(path)
	if err != nil {
		return
	}
	defer file.Close()
	decoder := xml.NewDecoder(io.LimitReader(file, maxReportBytes))
	decoder.Strict = false
	counted := false
	for {
		token, err := decoder.Token()
		if err != nil {
			if !errors.Is(err, io.EOF) && !counted {
				return
			}
			break
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "testcase" {
			continue
		}
		var testCase junitCase
		if err := decoder.DecodeElement(&testCase, &start); err != nil {
			break
		}
		counted = true
		c.found = true
		switch {
		case len(testCase.Failures) > 0 || len(testCase.Errors) > 0:
			c.counts.Failed++
			if len(c.counts.Failures) < maxFailures {
				c.counts.Failures = append(c.counts.Failures, testCase.failure(relative))
			}
		case testCase.Skipped != nil:
			c.counts.Skipped++
		default:
			c.counts.Passed++
		}
	}
}

// junitCase is one test case of a JUnit report.
type junitCase struct {
	Name      string         `xml:"name,attr"`
	ClassName string         `xml:"classname,attr"`
	File      string         `xml:"file,attr"`
	Failures  []junitProblem `xml:"failure"`
	Errors    []junitProblem `xml:"error"`
	Skipped   *struct{}      `xml:"skipped"`
}

// junitProblem is a failure or an error of a test case.
type junitProblem struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

// failure returns the failed test with its name, its file and its message.
func (t junitCase) failure(report string) *linkv1.TestFailure {
	name := t.Name
	if t.ClassName != "" {
		name = t.ClassName + "." + t.Name
	}
	file := t.File
	if file == "" {
		file = report
	}
	problems := append(append([]junitProblem{}, t.Failures...), t.Errors...)
	message := strings.TrimSpace(problems[0].Message)
	if message == "" {
		message = strings.TrimSpace(problems[0].Text)
	}
	return &linkv1.TestFailure{
		Name:    cut(name, maxFailureName),
		File:    cut(file, maxFailureName),
		Message: cut(message, maxFailureMessage),
	}
}
