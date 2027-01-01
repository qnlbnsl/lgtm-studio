package repositoryimport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"maps"
	"slices"
	"strings"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

const (
	maxItems       = 16384
	maxOccurrences = 524288
)

// Bound repeated allocations before decoding. A stream of empty submessages
// fits in a small upload but expands to millions of objects in memory.
func bounded(data []byte) bool {
	items, rows, hints := 0, 0, 0
	var check func([]byte, int) bool
	check = func(raw []byte, level int) bool {
		for len(raw) > 0 {
			field, typ, n := protowire.ConsumeTag(raw)
			if n < 0 {
				return false
			}
			raw = raw[n:]
			if level == 1 && field == 2 || level == 2 && (field == 6 || field == 7) {
				if typ != protowire.VarintType {
					return false
				}
				v, n := protowire.ConsumeVarint(raw)
				if n < 0 || v > 1 {
					return false
				}
				raw = raw[n:]
				continue
			}
			if typ != protowire.BytesType {
				return false
			}
			part, n := protowire.ConsumeBytes(raw)
			if n < 0 {
				return false
			}
			raw = raw[n:]
			switch {
			case level == 0 && field == 1:
				items++
				if items > maxItems || !check(part, 1) {
					return false
				}
			case level == 1 && field == 4:
				rows++
				if rows > maxOccurrences || !check(part, 2) {
					return false
				}
			case level == 1 && (field == 1 || field == 3), level == 2 && field >= 1 && field <= 5:
				if len(part) > 512 {
					return false
				}
				if level == 2 && field == 5 {
					hints++
					if hints > maxOccurrences {
						return false
					}
				}
			default:
				return false
			}
		}
		return true
	}
	return check(data, 0)
}

// Exchange reads the named commit, never the working tree. A source path
// must exist there even when it is present in the preview's markup.
func Exchange(ctx context.Context, repo *checkout.Checkout, op *link.ImportOperation, data []byte) (*link.ImportReceipt, []byte, error) {
	var inv link.ImportInventory
	if !importlimits.MatchesInventory(op, data) || !bounded(data) || proto.Unmarshal(data, &inv) != nil {
		return nil, nil, invalid
	}
	plan, err := Plan(&inv)
	if err != nil {
		return nil, nil, err
	}
	// Check source tokens once per file, independently of how many states
	// or screens reference them. A substring of another symbol is not evidence.
	symbols := map[string]map[string]bool{}
	for _, item := range inv.Items {
		file, source, ok := strings.Cut(item.Source, "#")
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(source, "@")
		if symbols[file] == nil {
			symbols[file] = map[string]bool{}
		}
		symbols[file][name] = true
	}
	err = repo.ImportSources(ctx, op.SourceCommit, slices.Sorted(maps.Keys(symbols)), func(file string, content []byte) error {
		wanted := symbols[file]
		if bytes.IndexByte(content, 0) >= 0 {
			return invalid
		}
		start := 0
		for i := 0; i <= len(content); i++ {
			if i < len(content) && identifierByte(content[i]) {
				continue
			}
			if i > start {
				delete(wanted, string(content[start:i]))
			}
			if len(wanted) == 0 {
				return nil
			}
			start = i + 1
		}
		return invalid
	})
	if err != nil {
		return nil, nil, err
	}
	if proto.Size(plan) > importlimits.PlanBytes {
		return nil, nil, invalid
	}
	body, err := (proto.MarshalOptions{Deterministic: true}).Marshal(plan)
	if err != nil {
		return nil, nil, err
	}
	hash := sha256.Sum256(body)
	return &link.ImportReceipt{Operation: op, PlanSize: uint64(len(body)), PlanSha256: hash[:]}, body, nil
}

func identifierByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '$' || c >= 128
}
