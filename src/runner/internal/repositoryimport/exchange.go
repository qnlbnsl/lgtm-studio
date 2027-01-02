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
func bounded(data []byte) bool { return boundedInventory(data, true) }

// CaptureInventory decodes a byte-stream inventory only for a managed preview.
func CaptureInventory(data []byte) ([]*link.ImportItem, error) {
	var inv link.ImportInventory
	if len(data) > 8<<20 || !boundedInventory(data, false) || proto.Unmarshal(data, &inv) != nil || len(inv.Items) == 0 {
		return nil, invalid
	}
	return inv.Items, nil
}

func boundedInventory(data []byte, planning bool) bool {
	items, rows, hints := 0, 0, 0
	var check func([]byte, int) bool
	check = func(raw []byte, level int) bool {
		for len(raw) > 0 {
			field, typ, n := protowire.ConsumeTag(raw)
			if n < 0 {
				return false
			}
			raw = raw[n:]
			if level == 0 && planning && field == 2 || level == 1 && field == 2 || level == 2 && (field == 6 || field == 7) || level == 4 && field == 8 {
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
			case level == 1 && field == 6 && planning:
				if len(part) == 0 || len(part) > 1<<20 || !check(part, 4) {
					return false
				}
			case level == 4 && (field == 6 || field == 7 || field == 11), level == 5 && field == 3:
				hints++
				nested := 6
				if level == 4 && field == 6 {
					nested = 5
				} else if level == 4 && field == 11 {
					nested = 7
				}
				if hints > maxOccurrences || len(part) == 0 || !check(part, nested) {
					return false
				}
			case level == 4 && (field >= 1 && field <= 5 || field == 9 || field == 10), level == 5 && field >= 1 && field <= 7, level == 6 && (field == 1 || field == 2), level == 7 && field >= 1 && field <= 3:
				if len(part) > 64<<10 {
					return false
				}
				if level == 4 && field == 3 {
					hints++
					if hints > maxOccurrences {
						return false
					}
				}
			case level == 1 && field == 5:
				if len(part) > 4096 || !check(part, 3) {
					return false
				}
			case level == 3 && field >= 1 && field <= 6:
				if len(part) > 2048 {
					return false
				}
			case level == 1 && field == 4:
				rows++
				if rows > maxOccurrences || !check(part, 2) {
					return false
				}
			case level == 1 && (field == 1 || field == 3), level == 2 && ((field >= 1 && field <= 5) || field == 8):
				if len(part) > 512 {
					return false
				}
				if level == 2 && (field == 5 || field == 8) {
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
	strict := map[string]bool{}
	for _, item := range inv.Items {
		if item.Source != "" {
			strict[item.Key] = true
		}
	}
	if err := resolveDeclarations(&inv); err != nil {
		return nil, nil, err
	}
	// Check source tokens once per file, independently of how many states
	// or screens reference them. A substring of another symbol is not evidence.
	symbols := map[string]map[string]bool{}
	for _, item := range inv.Items {
		if validate(item) != nil {
			return nil, nil, invalid
		}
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
	err := repo.ImportSources(ctx, op.SourceCommit, slices.Sorted(maps.Keys(symbols)), func(file string, content []byte) error {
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
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	// A checked inventory can include display labels that are not exported
	// symbols. Keep those as unresolved declarations, never as source proof.
	for _, item := range inv.Items {
		file, source, _ := strings.Cut(item.Source, "#")
		name, _, _ := strings.Cut(source, "@")
		if symbols[file][name] {
			if strict[item.Key] {
				return nil, nil, invalid
			}
			item.Source = ""
		}
	}
	plan, err := plan(&inv, false)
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
