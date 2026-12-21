package previews

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestWatchPreviewsSnapshotSaveAndRemoval(t *testing.T) {
	t.Parallel()
	f := newFixture(t, auth.Migrations())
	password, err := auth.NewPassword("preview-watch-fixture")
	if err != nil {
		t.Fatal(err)
	}
	sessions := auth.NewSessions(f.db, password)
	f.service.options.Sessions = sessions
	token, err := sessions.Issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	follower, err := store.StartFollower(t.Context(), f.db, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(follower.Close)
	f.service.options.Follower = follower
	origins, err := auth.NewOriginPolicy("http://127.0.0.1:8000", nil)
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(api.NewHandler(api.Options{Origins: origins, Sessions: sessions, Previews: f.service}))
	t.Cleanup(web.Close)
	client := lgtmv1connect.NewPreviewServiceClient(web.Client(), web.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req := connect.NewRequest(&lgtmv1.WatchPreviewsRequest{ProjectId: "p1"})
	req.Header().Set("Cookie", (&http.Cookie{Name: auth.CookieName, Value: token}).String())

	save := func(p *lgtmv1.SavePreviewRequest) *lgtmv1.Preview {
		t.Helper()
		saved, err := f.save(p)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	website := save(&lgtmv1.SavePreviewRequest{ProjectId: "p1", Name: "Website", Command: "make web", Port: 3000})
	docs := save(&lgtmv1.SavePreviewRequest{ProjectId: "p1", Name: "Docs", Command: "make docs", Port: 3001})
	stream, err := client.WatchPreviews(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()

	type wirePreview struct{ ID, Name string }
	receive := func() (frame struct {
		All       *struct{ Previews []wirePreview }
		Saved     *wirePreview
		RemovedID string
	}) {
		t.Helper()
		if !stream.Receive() {
			t.Fatalf("The preview watch ended: %v", stream.Err())
		}
		data, err := protojson.Marshal(stream.Msg())
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &frame); err != nil {
			t.Fatal(err)
		}
		return frame
	}
	first := receive()
	if first.All == nil || !reflect.DeepEqual(first.All.Previews, []wirePreview{{docs.Id, "Docs"}, {website.Id, "Website"}}) {
		t.Fatalf("The watch did not send the ordered initial snapshot: %v", stream.Msg())
	}
	// A repository's changes do not reach a project's watch.
	save(&lgtmv1.SavePreviewRequest{RepositoryId: "r1", Name: "Main", Command: "make web", Port: 3002})
	save(&lgtmv1.SavePreviewRequest{Id: website.Id, Name: "App", Command: "make web", Port: 3000})
	next := receive()
	if next.All != nil || next.RemovedID != "" || next.Saved == nil || *next.Saved != (wirePreview{website.Id, "App"}) {
		t.Fatalf("The watch did not send just the saved preview: %v", stream.Msg())
	}
	if _, err := f.service.RemovePreview(t.Context(), connect.NewRequest(&lgtmv1.RemovePreviewRequest{Id: docs.Id})); err != nil {
		t.Fatal(err)
	}
	last := receive()
	if last.All != nil || last.Saved != nil || last.RemovedID != docs.Id {
		t.Fatalf("The watch did not send just the removed identifier: %v", stream.Msg())
	}
}
