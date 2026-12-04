package terminals

import (
	"strings"
	"unicode"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
)

func printableLabel(value string, limit int) bool {
	return len(value) <= limit && utf8.ValidString(value) && !strings.ContainsFunc(value, func(r rune) bool {
		return !unicode.IsPrint(r)
	})
}

func commandName(value string) bool {
	if len(value) > 64 {
		return false
	}
	for i, r := range value {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' {
			continue
		}
		if i == 0 || !strings.ContainsRune(".+-", r) {
			return false
		}
	}
	return true
}

func ownerShellContext(report *linkv1.TerminalContextReport) *lgtmv1.OwnerShellContext {
	directory, command := report.GetDirectory(), report.GetCommand()
	if !printableLabel(directory, 1024) || (directory != "" && !strings.HasPrefix(directory, "/")) || !commandName(command) ||
		(report.GetStartingDirectory() && (command != "" || report.GetGitRef() != nil)) {
		return nil
	}
	snapshot := &lgtmv1.OwnerShellContext{
		Directory: directory, Command: command, StartingDirectory: report.GetStartingDirectory(),
	}
	switch ref := report.GetGitRef().(type) {
	case *linkv1.TerminalContextReport_Branch:
		if ref.Branch == "" || !printableLabel(ref.Branch, 256) || strings.ContainsAny(ref.Branch, " ~^:?*[\\") {
			return nil
		}
		snapshot.GitRef = &lgtmv1.OwnerShellContext_Branch{Branch: ref.Branch}
	case *linkv1.TerminalContextReport_DetachedHead:
		if len(ref.DetachedHead) != 40 && len(ref.DetachedHead) != 64 || strings.ContainsFunc(ref.DetachedHead, func(r rune) bool {
			return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f')
		}) {
			return nil
		}
		snapshot.GitRef = &lgtmv1.OwnerShellContext_DetachedHead{DetachedHead: ref.DetachedHead}
	}
	return snapshot
}

// admitContext accepts reports only from the terminal's current machine call and keeper sequence.
func (t *live) admitContext(call *machinecalls.Long, report *linkv1.TerminalContextReport) {
	snapshot := ownerShellContext(report)
	if snapshot == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended || call == nil || t.call != call || report.GetSequence() <= t.contextSequence {
		return
	}
	t.contextSequence = report.GetSequence()
	t.shellContext = snapshot
	t.changed()
}

// terminalView adds the current in-memory snapshot to a terminal record.
func (s *Service) terminalView(r record) *lgtmv1.Terminal {
	view := r.view()
	if t := s.lookup(r.id); t != nil {
		t.mu.Lock()
		view.OwnerShellContext = t.shellContext
		t.mu.Unlock()
	}
	return view
}
