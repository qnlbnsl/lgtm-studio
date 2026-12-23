//go:build linux || darwin

package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
)

const (
	promotionFileLimit   = 1 << 20
	promotionEditLimit   = 128
	promotionBytesLimit  = 8 << 20
	promotionLedgerLimit = 16 << 20
)

var errPromotionEvidence = errors.New("Studio could not verify which changes belong to this chat. Save or restore the disputed files and retry.")

// The keeper owns this record while the agent runs. It lives outside the
// checkout and survives both a runner restart and closing an idle chat.
// Never put file contents, tool arguments or local paths into a report.
type promotionRecord struct {
	Agent, Source string
	Device, Inode uint64
	Edits         map[string]promotionEdit
	Disputed      map[string]bool
	Incomplete    bool
	Pending       bool
}

type promotionLedger struct {
	path    string
	git     string
	root    *os.File
	record  promotionRecord
	initial map[string]promotionImage
	pending map[string]*promotionCall
	unknown bool
}

// The startup snapshot retains no contents of unrelated files. An empty
// object marks a pre-existing path whose ownership cannot be established.
type promotionImage struct {
	object string
	mode   os.FileMode
	hash   [sha256.Size]byte
}

func promotionLedgerPath(stateDir, agent string) string {
	return filepath.Join(stateDir, "chat-edits", fmt.Sprintf("%x.json", sha256.Sum256([]byte(agent))))
}

func readPromotionRecord(path, agent, source string, root *os.File, create bool) (promotionRecord, error) {
	var stat syscall.Stat_t
	if agent == "" || !filepath.IsAbs(source) || syscall.Fstat(int(root.Fd()), &stat) != nil {
		return promotionRecord{}, errPromotionEvidence
	}
	record := promotionRecord{
		Agent: agent, Source: source, Device: uint64(stat.Dev), Inode: stat.Ino,
		Edits: make(map[string]promotionEdit), Disputed: make(map[string]bool),
	}
	file, err := openGuardPrivateFile(path, os.O_RDONLY)
	if create && errors.Is(err, os.ErrNotExist) {
		return record, nil
	}
	if err != nil {
		return promotionRecord{}, errPromotionEvidence
	}
	defer file.Close()
	var saved promotionRecord
	data, err := io.ReadAll(io.LimitReader(file, promotionLedgerLimit+1))
	if err != nil || len(data) > promotionLedgerLimit || json.Unmarshal(data, &saved) != nil ||
		record.Agent != saved.Agent || record.Source != saved.Source || record.Inode != saved.Inode ||
		record.Device != saved.Device || !saved.valid() {
		return promotionRecord{}, errPromotionEvidence
	}
	return saved, nil
}

func (r promotionRecord) valid() bool {
	if r.Edits == nil || r.Disputed == nil || len(r.Edits) > promotionEditLimit || len(r.Disputed) > promotionEditLimit {
		return false
	}
	for path := range r.Disputed {
		if !validPromotionPath(path) {
			return false
		}
	}
	for path, edit := range r.Edits {
		if path != edit.Path {
			return false
		}
	}
	return validPromotionEdits(promotionValues(r.Edits))
}

func validPromotionImage(data []byte, mode os.FileMode) bool {
	return mode == mode.Perm() && len(data) <= promotionFileLimit && (len(data) == 0 || mode != 0)
}

func (l *promotionLedger) save() error {
	l.record.Incomplete = l.unknown
	l.record.Pending = len(l.pending) != 0
	data, err := json.Marshal(l.record)
	if err != nil || len(data) > promotionLedgerLimit {
		return errPromotionEvidence
	}
	return state.WriteAtomic(filepath.Dir(l.path), filepath.Base(l.path), data)
}

func openPromotionLedger(stateDir, agent string, checkout *folders.Reserved) (*promotionLedger, error) {
	if !filepath.IsAbs(stateDir) {
		return nil, errPromotionEvidence
	}
	path := promotionLedgerPath(stateDir, agent)
	if _, err := privateHarnessFolder(filepath.Dir(path)); err != nil {
		return nil, errPromotionEvidence
	}
	record, err := readPromotionRecord(path, agent, checkout.Path, checkout.Dir, true)
	if err != nil {
		return nil, err
	}
	return &promotionLedger{
		path: path, root: checkout.Dir, record: record, pending: make(map[string]*promotionCall),
		unknown: record.Incomplete || record.Pending,
	}, nil
}

// Only the runner has the search path used by the checkout inspector. Resolve
// an interrupted call before a new keeper takes ownership, and only if the
// inspector can prove the entire checkout is clean.
func (l *promotionLedger) recoverInterrupted(ctx context.Context) bool {
	if !l.unknown {
		return false
	}
	facts, _ := folders.Inspect(ctx, l.record.Source, "")
	if !facts.GetClean() {
		return false
	}
	l.unknown = false
	clear(l.record.Edits)
	clear(l.record.Disputed)
	return true
}

func (opts *Options) startPromotionLedger(ctx context.Context, agent string, checkout *folders.Reserved) (*promotionLedger, error) {
	stateDir, git := opts.promotionStateDir, opts.promotionGit
	if opts.keeperCheckout == nil {
		stateDir, git = opts.StateDir, worktreeGit()
	}
	if !filepath.IsAbs(git) {
		return nil, errPromotionEvidence
	}
	l, err := openPromotionLedger(stateDir, agent, checkout)
	if err != nil {
		return nil, err
	}
	l.git = git
	if opts.keeperCheckout == nil {
		l.recoverInterrupted(ctx)
	}
	l.initial = promotionSnapshot(ctx, git, checkout.Dir, checkout.Path)
	if l.initial == nil {
		l.unknown = true
	}
	// A restart cannot extend an earlier edit through an owner's change.
	for path, edit := range l.record.Edits {
		data, mode, err := readPromotionFile(l.root, path, promotionFileLimit)
		if err != nil || mode != edit.AfterMode || !bytes.Equal(data, edit.After) {
			l.record.Disputed[path] = true
		}
	}
	return l, l.save()
}

// Read the index as data. Running a worktree diff or status here could run a
// repository's clean filters. Validate the Git blob against the bytes actually
// observed before launch when an edit names a path.
func promotionSnapshot(ctx context.Context, git string, root *os.File, source string) map[string]promotionImage {
	index, err := worktreeGitOutputLimit(ctx, git, source, maxWorktreeIndexListing, "ls-files", "-v", "--stage", "-z")
	if err != nil {
		return nil
	}
	images := make(map[string]promotionImage)
	for entry := range strings.SplitSeq(index, "\x00") {
		if entry == "" {
			continue
		}
		header, path, found := strings.Cut(entry, "\t")
		fields := strings.Fields(header)
		if !found || len(fields) != 4 || ctx.Err() != nil {
			return nil
		}
		images[path] = promotionImage{}
		if fields[0] != "H" || fields[3] != "0" || fields[1] != "100644" && fields[1] != "100755" || !validPromotionPath(path) {
			continue
		}
		data, mode, err := readPromotionFile(root, path, promotionFileLimit)
		if err == nil && mode != 0 && (mode&0100 != 0) == (fields[1] == "100755") {
			images[path] = promotionImage{object: fields[2], mode: mode, hash: sha256.Sum256(data)}
		}
	}
	for _, ignored := range []bool{false, true} {
		args := []string{"ls-files", "-z", "--others", "--exclude-standard"}
		if ignored {
			args = append(args, "--ignored", "--directory")
		}
		others, err := worktreeGitOutputLimit(ctx, git, source, maxWorktreeIndexListing, args...)
		if err != nil {
			return nil
		}
		for path := range strings.SplitSeq(others, "\x00") {
			if path != "" {
				images[strings.TrimSuffix(path, "/")] = promotionImage{}
			}
		}
	}
	return images
}

func (l *promotionLedger) before(ctx context.Context, path string) (promotionEdit, bool) {
	if edit, exists := l.record.Edits[path]; exists {
		return edit, true
	}
	edit := promotionEdit{Path: path}
	for parent := filepath.Dir(path); parent != "."; parent = filepath.Dir(parent) {
		if _, blocked := l.initial[parent]; blocked {
			return edit, false
		}
	}
	if image, exists := l.initial[path]; exists {
		if image.object == "" {
			return edit, false
		}
		blob, err := worktreeGitOutputLimit(ctx, l.git, l.record.Source, promotionFileLimit, "cat-file", "blob", image.object)
		if err != nil {
			return edit, false
		}
		// The Git helper strips a single trailing newline. Only the observed
		// hash can decide whether the file had that newline.
		data := []byte(blob)
		if sha256.Sum256(data) != image.hash {
			data = append(data, '\n')
			if sha256.Sum256(data) != image.hash {
				return edit, false
			}
		}
		edit.Before, edit.After, edit.BeforeMode, edit.AfterMode = data, data, image.mode, image.mode
	}
	return edit, promotionBaseMatches(ctx, l.git, l.record.Source, []promotionEdit{edit})
}

func promotionEdits(ctx context.Context, stateDir, agent, source string) ([]promotionEdit, error) {
	path := promotionLedgerPath(stateDir, agent)
	if !isPrivateHarnessFolder(filepath.Dir(path)) {
		return nil, errPromotionEvidence
	}
	root, err := promotionRoot(ctx, source)
	if err != nil {
		return nil, errPromotionEvidence
	}
	defer root.Close()
	record, err := readPromotionRecord(path, agent, source, root, false)
	if err != nil || ctx.Err() != nil || record.Pending {
		return nil, errPromotionEvidence
	}
	if record.Incomplete {
		// An interrupted call without a proven path can only be cleared
		// by saving the work first.
		if facts, _ := folders.Inspect(ctx, source, ""); facts.GetClean() {
			return nil, nil
		}
		return nil, errPromotionEvidence
	}
	for name := range record.Disputed {
		// A committed or restored path needs no transfer. Other owners'
		// changes elsewhere in the checkout need not be disturbed.
		data, mode, err := readPromotionFile(root, name, promotionFileLimit)
		if err != nil || !promotionBaseMatches(ctx, worktreeGit(), source, []promotionEdit{{Path: name, Before: data, BeforeMode: mode}}) {
			return nil, errPromotionEvidence
		}
		delete(record.Edits, name)
	}
	edits := promotionValues(record.Edits)
	slices.SortFunc(edits, func(a, b promotionEdit) int { return strings.Compare(a.Path, b.Path) })
	return edits, nil
}

// A committed or reverted change needs no transfer. Only staging may drop
// these entries. Cleanup uses the staged set even after a partial restore.
func pendingPromotionEdits(ctx context.Context, source string, edits []promotionEdit) ([]promotionEdit, error) {
	if len(edits) == 0 {
		return nil, ctx.Err()
	}
	root, err := promotionRoot(ctx, source)
	if err != nil {
		return nil, errPromotionEvidence
	}
	defer root.Close()
	pending := make([]promotionEdit, 0, len(edits))
	for _, edit := range edits {
		data, mode, err := readPromotionFile(root, edit.Path, promotionFileLimit)
		if err != nil {
			return nil, errPromotionEvidence
		}
		if (mode == edit.BeforeMode && bytes.Equal(data, edit.Before) || mode == edit.AfterMode && bytes.Equal(data, edit.After)) &&
			promotionBaseMatches(ctx, worktreeGit(), source, []promotionEdit{{Path: edit.Path, Before: data, BeforeMode: mode}}) {
			continue
		}
		pending = append(pending, edit)
	}
	return pending, ctx.Err()
}
