package teams

import (
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
)

func TestMergeNoticeOmitsOwnerText(t *testing.T) {
	t.Parallel()
	secret := "private reason"
	text := mergeNoticeText(projects.MergeNotice{Kind: projects.MergeDeclined, Merge: &webv1.ProjectMerge{DeclineNote: &secret}})
	if text == "" || strings.Contains(text, secret) {
		t.Fatal(text)
	}
}
