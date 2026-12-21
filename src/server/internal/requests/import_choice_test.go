package requests

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func TestImportScopeChoices(t *testing.T) {
	products := []*linkv1.QuestionOption{{Label: "Legacy", Description: "Retired site.", ComponentPaths: []string{"legacy"}}, {Label: "Site", Description: "Current build.", ComponentPaths: []string{"apps/web"}}}
	options := []*linkv1.QuestionOption{{Label: "Legacy", Description: "Retired site."}, {Label: "Site", Description: "Current build."}}
	makeForm := func(r *linkv1.AskOwnerRequest) *linkv1.QuestionAsked {
		return &linkv1.QuestionAsked{Questions: []*linkv1.Question{{Text: "Choose", Options: r.Options, OwnText: true}}}
	}
	single := &linkv1.AskOwnerRequest{ImportChoice: "products", Options: products[:1]}
	form := makeForm(single)
	if err := shapeImportForm(single, form); err != nil || form.Questions[0].OwnText {
		t.Fatal("single product confirmation", err)
	}
	for _, r := range []*linkv1.AskOwnerRequest{
		{ImportChoice: "products", Options: products, ActiveProducts: []string{"Site"}},
		{ImportChoice: "coverage"},
		{ImportChoice: "environment"}, {ImportChoice: "testing"},
		{ImportChoice: "design_source"},
		{ImportChoice: "previews", Options: options},
	} {
		form := makeForm(r)
		if err := shapeImportForm(r, form); err != nil {
			t.Fatal(err)
		}
		data, err := proto.Marshal(form)
		if err != nil {
			t.Fatal(err)
		}
		var view webv1.QuestionAsked
		if err = proto.Unmarshal(data, &view); err != nil {
			t.Fatal(err)
		}
		if view.ImportChoice != r.ImportChoice || view.Questions[0].Multiple != (r.ImportChoice == "products") {
			t.Fatalf("unexpected question: %v", view.String())
		}
		switch r.ImportChoice {
		case "products":
			if len(view.SuggestedOptions) != 1 || view.SuggestedOptions[0] != 1 {
				t.Fatal("retired product included or active product omitted")
			}
		case "testing":
			if view.Questions[0].OwnText || len(view.SuggestedOptions) != 1 || view.SuggestedOptions[0] != 1 || len(view.Questions[0].Options) != 3 {
				t.Fatal("testing must default to configuration without execution")
			}
		case "coverage":
			if len(view.SuggestedOptions) != 1 || view.SuggestedOptions[0] != 0 || len(view.Questions[0].Options) != 4 {
				t.Fatal("missing coverage options")
			}
		default:
			if len(view.SuggestedOptions) != 0 {
				t.Fatal("unexpected default")
			}
		}
	}
	for _, r := range []*linkv1.AskOwnerRequest{
		{ImportChoice: "products", Options: products, ActiveProducts: []string{"Unknown"}},
		{ImportChoice: "products", Options: products, ActiveProducts: []string{"Site", "Site"}},
		{ImportChoice: "products", Options: options[:1]},
		{ImportChoice: "products", Options: []*linkv1.QuestionOption{products[0], products[0]}},
		{ImportChoice: "previews", Options: options, Multiple: true},
		{ImportChoice: "coverage", Options: options},
		{ImportChoice: "coverage", Recommendation: proto.String("Complete")},
		{ImportChoice: "coverage", Grant: 1},
		{ImportChoice: "coverage", ImportDeliverables: []string{"Import again"}},
		{ImportChoice: "design_source", ActiveProducts: []string{"Site"}},
		{ImportChoice: "unsupported"},
	} {
		if shapeImportForm(r, makeForm(r)) == nil {
			t.Fatalf("accepted invalid scope request: %s", r)
		}
	}
}
