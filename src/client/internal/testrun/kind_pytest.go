package testrun

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const kindPytest = "pytest"

type pytestKind struct{}

func (pytestKind) list(ctx context.Context, w *workspace) ([]string, string, error) {
	result := w.launch.run(ctx, process{
		argv: []string{pytestTool(w), "--collect-only", "-q"}, dir: w.folders.source,
		env: w.env, loopback: w.suite.loopback(), limit: defaultPrepareMax, keep: listOutputLimit,
	})
	// Pytest exits with status 5 when it collects no tests.
	if result.err == nil && !result.atLimit && result.exitCode == 5 {
		return nil, "", nil
	}
	if result.err != nil || result.exitCode != 0 || result.atLimit {
		return fileListError(kindPytest, result)
	}

	var items []string
	for line := range strings.SplitSeq(result.output, "\n") {
		file := pytestListedFile(strings.TrimSuffix(line, "\r"))
		if _, exists := sourceTestFile(w, file); exists {
			items = append(items, filepath.ToSlash(file))
		}
	}
	if len(items) == 0 || len(result.output) >= listOutputLimit {
		err := errors.New("the pytest list did not produce a complete list of test files")
		return nil, withWords(result.output, err.Error()), err
	}
	slices.Sort(items)
	return slices.Compact(items), "", nil
}

// Pytest prints node identifiers with one quiet flag and a count per file with two.
func pytestListedFile(line string) string {
	if file, _, ok := strings.Cut(line, "::"); ok {
		return file
	}
	if at := strings.LastIndex(line, ": "); at >= 0 {
		if count, err := strconv.Atoi(line[at+2:]); err == nil && count > 0 {
			return line[:at]
		}
	}
	return ""
}

func (pytestKind) ready(context.Context, *workspace, []string) (string, error) { return "", nil }

func (pytestKind) run(ctx context.Context, w *workspace, item string, limit time.Duration) itemResult {
	file, exists := sourceTestFile(w, item)
	if !exists {
		return missingTestFile(item)
	}
	result := w.launch.run(ctx, process{
		argv: []string{pytestTool(w), "-q", "--", file}, dir: w.folders.source,
		env: w.env, loopback: w.suite.loopback(), limit: limit,
	})
	return judge(item, result, result.exitCode == 0, false)
}

func pytestTool(w *workspace) string {
	return preparedTool(kindPytest, filepath.Join(w.folders.home, "venv", "bin", kindPytest),
		filepath.Join(w.folders.source, ".venv", "bin", kindPytest))
}
