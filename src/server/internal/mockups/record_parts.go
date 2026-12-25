package mockups

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// designPathsReserved leaves room for the paths of the design record in a setup.
const designPathsReserved = 256

var (
	errPartSize = store.NewDomainError("One record_mocks call holds at most 64 screens, 128 components, 256 fields and 60 KiB. " +
		"Record the first part, then send each further part with add_to_record. Nothing was saved.")
	errRecordSize = store.NewDomainError(fmt.Sprintf("The combined mockup record would hold more than %d screens, %d components, %d fields, %d paths or %d KiB. Nothing was saved.",
		importlimits.Screens, importlimits.Components, importlimits.Fields, importlimits.Paths-designPathsReserved, importlimits.RecordBytes>>10))
)

// checkPart holds the limits of one call. The record that the parts form has its own limits.
func checkPart(req *linkv1.RecordMocksRequest) error {
	if req == nil {
		return errInvalid
	}
	if proto.Size(req) > 60<<10 || len(req.Screens) > 64 || len(req.Components) > 128 || len(req.Fields) > 256 {
		return errPartSize
	}
	return nil
}

func checkRecordSize(req *linkv1.RecordMocksRequest, paths []string) error {
	if len(req.Screens) > importlimits.Screens || len(req.Components) > importlimits.Components || len(req.Fields) > importlimits.Fields {
		return errRecordSize
	}
	unique := slices.Compact(slices.Sorted(slices.Values(paths)))
	// The committed setup holds the record as JSON.
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if len(unique) > importlimits.Paths-designPathsReserved || len(data) > importlimits.RecordBytes {
		return errRecordSize
	}
	return nil
}

// combineMocks adds a part to the saved record. It returns the new record and the revision that it
// extends. A component or a field also keeps the screens of the saved entry, so a component that
// two parts share is linked to the screens of both.
func combineMocks(ctx context.Context, q querier, t target, part *linkv1.RecordMocksRequest) (*linkv1.RecordMocksRequest, uint32, error) {
	last, err := selectMock(ctx, q, t.key(), "", 0)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, err
	}
	record := proto.CloneOf(part)
	record.AddToRecord = false
	if !part.AddToRecord || last.record == nil {
		return record, last.number, nil
	}
	added := record
	record = proto.CloneOf(last.record)
	record.Commit = added.Commit
	if added.Note != "" {
		record.Note = added.Note
	}
	if added.DesignFile != "" {
		record.DesignFile = added.DesignFile
	}
	record.Screens = addEntries(record.Screens, added.Screens, (*linkv1.MockScreenRecord).GetId, nil)
	record.Components = addEntries(record.Components, added.Components, (*linkv1.MockComponentRecord).GetId, func(old, new *linkv1.MockComponentRecord) {
		new.ScreenIds = allScreens(old.ScreenIds, new.ScreenIds)
	})
	record.Fields = addEntries(record.Fields, added.Fields, func(f *linkv1.MockFieldRecord) string {
		return f.GetEntity() + "\x00" + f.GetName()
	}, func(old, new *linkv1.MockFieldRecord) { new.ScreenIds = allScreens(old.ScreenIds, new.ScreenIds) })
	return record, last.number, nil
}

// addEntries replaces each saved entry that a new one names, at its place, and appends the others.
// Two new entries with the same name both stay, so the check of the record still finds them.
func addEntries[E any](saved, added []*E, name func(*E) string, keep func(old, new *E)) []*E {
	places := make(map[string]int, len(saved))
	for i, entry := range saved {
		places[name(entry)] = i
	}
	out := slices.Clone(saved)
	for _, entry := range added {
		i, ok := places[name(entry)]
		if !ok {
			out = append(out, entry)
			continue
		}
		delete(places, name(entry))
		if keep != nil {
			keep(saved[i], entry)
		}
		out[i] = entry
	}
	return out
}

func allScreens(old, new []string) []string {
	out := slices.Clone(old)
	for _, id := range new {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// recordMocks saves a record or a part of one. Another part that was saved during the lookup of the
// paths is combined again, under the lock that the first attempt took.
func (s *Service) recordMocks(ctx context.Context, tx *store.Tx, c caller, req *linkv1.RecordMocksRequest) (*linkv1.CallToolResponse, error) {
	if err := checkPart(req); err != nil {
		return toolRefusal(err)
	}
	for {
		record, base, err := combineMocks(ctx, tx, c.target, req)
		if err != nil {
			return nil, err
		}
		paths, err := mockPaths(record)
		if err != nil {
			return toolRefusal(err)
		}
		if problem, err := importLinks(ctx, tx, c.projectID, record); err != nil {
			return nil, err
		} else if problem != "" {
			return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{
				Refusal: &linkv1.ToolRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: problem},
			}}, nil
		}
		preview, err := previewCheckout(ctx, tx, c.projectID, c.place)
		if err != nil {
			return nil, err
		}
		objects, err := s.resolveObjects(ctx, preview, record.Commit, paths)
		if err != nil {
			return toolRefusal(err)
		}
		if req.AddToRecord {
			if _, err := resolveTarget(ctx, tx, c.target, true); err != nil {
				return nil, err
			}
			last, err := selectMock(ctx, tx, c.target.key(), "", 0)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
			if last.number != base {
				continue
			}
		}
		result, err := saveMocks(ctx, tx, c, record, objects)
		if err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RecordMocks{RecordMocks: result}}, nil
	}
}
