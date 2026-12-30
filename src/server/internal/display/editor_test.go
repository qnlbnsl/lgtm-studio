package display

import (
	"net/http"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
)

func TestEditorRenewalIsScopedAndExpires(t *testing.T) {
	t.Parallel()
	now := time.Now()
	l := New(Options{Now: func() time.Time { return now }, PreviewIdle: time.Minute})
	defer l.Close()
	open := func(kind Kind, session auth.Verifier) Frame {
		t.Helper()
		// Use the in-memory listener so the clock is the only external input.
		f, err := l.open(t.Context(), Spec{Kind: kind, Owner: "drawing", KeyInPath: true, Handler: http.NotFoundHandler()}, session)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	ctx := t.Context()
	editor := open(KindEditor, auth.Verifier{})
	foreign := open(KindEditor, auth.Verifier{1})
	page := open(KindPage, auth.Verifier{})
	preview := open(KindPreview, auth.Verifier{})
	for _, other := range []Frame{page, preview, foreign} {
		if _, ok := l.RenewEditor(ctx, other.ID, "drawing"); ok {
			t.Fatal("Renewed a different page or session")
		}
	}
	if _, ok := l.RenewEditor(ctx, editor.ID, "other"); ok {
		t.Fatal("Renewed a different drawing")
	}
	if _, ok := l.RenewPreview(ctx, editor.ID, "drawing"); ok {
		t.Fatal("Renewed an editor as a preview")
	}
	l.ReleasePage(ctx, preview.ID)
	if renewed, ok := l.RenewPreview(ctx, preview.ID, "drawing"); !ok || !renewed.ExpiresAt.Equal(now.Add(time.Minute)) {
		t.Fatal("The preview lost its own renewal lifetime")
	}
	l.ReleasePage(ctx, foreign.ID)
	if _, ok := l.Owner(foreign.ID); !ok {
		t.Fatal("Another viewer released the editor")
	}
	now = now.Add(8 * time.Minute)
	renewed, ok := l.RenewEditor(ctx, editor.ID, "drawing")
	if !ok || renewed.ID != editor.ID || renewed.URL != editor.URL || !renewed.ExpiresAt.Equal(now.Add(defaultPageLife)) {
		t.Fatal("Renewal changed the editor address or lost its deadline")
	}
	now = now.Add(3 * time.Minute)
	l.sweep()
	if _, ok := l.Owner(editor.ID); !ok {
		t.Fatal("Renewed editor expired early")
	}
	for _, other := range []Frame{page, preview, foreign} {
		if _, ok := l.Owner(other.ID); ok {
			t.Fatal("An unrenewed frame stayed open")
		}
	}
	now = renewed.ExpiresAt
	if _, ok := l.RenewEditor(ctx, editor.ID, "drawing"); ok {
		t.Fatal("Renewal revived an expired editor")
	}
	l.sweep()
	if _, ok := l.Owner(editor.ID); ok {
		t.Fatal("Abandoned editor remained open")
	}
}
