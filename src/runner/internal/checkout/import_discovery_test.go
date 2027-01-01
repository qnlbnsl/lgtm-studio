package checkout

import (
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
	"strings"
	"testing"
)

func TestImportDiscoveryOverflow(t *testing.T) {
	inv := &web.RepositoryInventory{Head: strings.Repeat("x", (58<<10)-64)}
	scanSource{}.discoveryFacts(inv, nil, nil, nil)
	if len(inv.GetDiscovery().GetQuestions()) != 1 || proto.Size(inv) > 63<<10 {
		t.Fatal("missing inventory overflow notice")
	}
}
