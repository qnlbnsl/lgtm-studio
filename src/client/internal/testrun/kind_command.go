package testrun

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// suiteKind lists and runs the items of one kind of suite.
type suiteKind interface {
	// list returns the items of the suite, sorted, or the output of the failure.
	list(ctx context.Context, w *workspace) ([]string, string, error)
	// ready makes the named items of a part runnable, for example by building their programs.
	ready(ctx context.Context, w *workspace, items []string) (string, error)
	// run runs one item in its own process, stopped at limit.
	run(ctx context.Context, w *workspace, item string, limit time.Duration) itemResult
}

func kindOf(suite *Suite) suiteKind {
	switch suite.Kind {
	case kindGo:
		return &goKind{suite: suite, packages: make(map[string]goPackage)}
	case kindCommand:
		return &commandKind{suite: suite}
	default:
		return nil
	}
}

// workspace is what the items of one part run in.
type workspace struct {
	launch  *launcher
	folders partFolders
	env     []string
	suite   *Suite
	slots   int
	// changes select the items of a list of the scope changed; nil lists every item.
	changes *changes
}

func (w *workspace) shell(ctx context.Context, text, dir string, limit time.Duration, keep int) processResult {
	return w.launch.run(ctx, process{
		argv: []string{"sh", "-c", text}, dir: dir, env: w.env, limit: limit, loopback: w.suite.loopback(), keep: keep,
	})
}

// commandKind is the kind command: whole runs the suite as one item named after the suite, or
// list prints one item on each line and run runs one item. It keeps the items that it listed, so
// that the lister's own part finds its items without listing again.
type commandKind struct {
	suite  *Suite
	listed []string
}

func (k *commandKind) list(ctx context.Context, w *workspace) ([]string, string, error) {
	c := k.suite.Command
	if c.Whole != "" {
		return []string{k.suite.Key}, "", nil
	}
	result := w.shell(ctx, c.List, w.folders.source, defaultPrepareMax, listOutputLimit)
	if result.err != nil || result.exitCode != 0 || result.atLimit {
		return nil, fmt.Sprintf("$ %s\n%s", c.List, tailText(result.output, outputLimit)), fmt.Errorf("testrun: the list command failed")
	}
	items, output, err := parseItems(result.output)
	if err == nil {
		k.listed = items
	}
	return items, output, err
}

// missing returns the named items that the runner knows the suite does not have (rule 52): any
// item but the suite's key for a whole command, and an item that the lister's own list did not
// print. A runner that did not list the suite does not list it again, and runs the items.
func (k *commandKind) missing(_ context.Context, _ *workspace, items []string) []string {
	known := []string{k.suite.Key}
	if k.suite.Command.Whole == "" {
		if k.listed == nil {
			return nil
		}
		known = k.listed
	}
	var missing []string
	for _, item := range items {
		if _, found := slices.BinarySearch(known, item); !found {
			missing = append(missing, item)
		}
	}
	return missing
}

// parseItems reads one item on each line, without empty lines, sorted and without repeats.
func parseItems(output string) ([]string, string, error) {
	var items []string
	for line := range strings.SplitSeq(output, "\n") {
		item := strings.TrimRight(line, "\r")
		if strings.TrimSpace(item) == "" {
			continue
		}
		if !validText(item, itemLimit) {
			return nil, "an item is larger than 1 KiB or is not text: " + tailText(item, 128), fmt.Errorf("testrun: the list holds an invalid item")
		}
		items = append(items, item)
	}
	slices.Sort(items)
	return slices.Compact(items), "", nil
}

// listOutputLimit is how much output a list may print: the most items of a leg, each of at most
// 1 KiB, fit in it.
const listOutputLimit = 32 << 20

func (k *commandKind) ready(context.Context, *workspace, []string) (string, error) { return "", nil }

func (k *commandKind) run(ctx context.Context, w *workspace, item string, limit time.Duration) itemResult {
	c := k.suite.Command
	text := c.Whole
	if text == "" {
		text = strings.ReplaceAll(c.Run, "{item}", shellQuote(item))
	}
	result := w.shell(ctx, text, w.folders.source, limit, 0)
	return judge(item, result, result.err == nil && result.exitCode == 0 && !result.signaled, false)
}

// shellQuote quotes a word for sh.
func shellQuote(word string) string {
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}
