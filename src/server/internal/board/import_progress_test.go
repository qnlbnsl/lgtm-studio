package board

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The owner's answers leave out the unchecked products, a skipped interface and discovery-only testing,
// and they do so from the durable request records.
func TestImportLeftOutReadsAnsweredChoices(t *testing.T) {
	f := newFixture(t)
	options := func(labels ...string) []*linkv1.QuestionOption {
		var out []*linkv1.QuestionOption
		for _, l := range labels {
			out = append(out, &linkv1.QuestionOption{Label: l})
		}
		return out
	}
	body := func(labels ...string) []byte {
		raw, err := proto.Marshal(&linkv1.QuestionAsked{Questions: []*linkv1.Question{{Options: options(labels...)}}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	answer := func(picked ...uint32) []byte {
		raw, err := proto.Marshal(&webv1.RequestAnswer{Answer: &webv1.RequestAnswer_Answers{Answers: &webv1.QuestionAnswers{Answers: []*webv1.QuestionAnswer{{Options: picked}}}}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	f.write("tables", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE requests(id text,project_id text,open boolean,outcome smallint,body bytea,answer bytea);
 CREATE TABLE import_choices(project_id text,kind text,request_id text);
 UPDATE import_options SET testing='discover' WHERE project_id='p1'`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO import_options(project_id,testing) VALUES ('p1','discover')"); err != nil {
			return err
		}
		answered := int16(webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED)
		for _, r := range []struct {
			id, kind     string
			body, answer []byte
		}{
			{"q1", "products", body("Web", "Worker", "Docs"), answer(0, 2)},
			{"q2", "coverage", body("Complete", "Essential", "Custom", "Skip UI"), answer(3)},
		} {
			if _, err := tx.Exec(ctx, "INSERT INTO requests VALUES ($1,'p1',false,$2,$3,$4)", r.id, answered, r.body, r.answer); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO import_choices VALUES ('p1',$1,$2)", r.kind, r.id); err != nil {
				return err
			}
		}
		return nil
	})
	var left []*webv1.ImportLeftOut
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) (err error) {
		left, err = importLeftOut(ctx, tx, "p1")
		return
	}); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, l := range left {
		got[l.Kind+":"+l.Label] = l.Answer
	}
	want := map[string]string{"product:Worker": "", "interface:interface": "Skip UI", "tests:tests": "Discover only"}
	if len(got) != len(want) {
		t.Fatal("wrong left out", got)
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Fatal("wrong left out", k, got)
		}
	}
}
