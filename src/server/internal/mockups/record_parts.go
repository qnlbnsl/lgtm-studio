package mockups

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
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
// replaces, or the problem of a rename. A component or a field also keeps the screens of the saved entry, so a component that
// two parts share is linked to the screens of both.
func combineMocks(ctx context.Context, q querier, t target, part *linkv1.RecordMocksRequest) (*linkv1.RecordMocksRequest, uint32, string, error) {
	last, err := selectMock(ctx, q, t.key(), "", 0)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, "", err
	}
	record := proto.CloneOf(part)
	record.AddToRecord, record.OmittedStates = false, nil
	if last.record == nil {
		return record, last.number, "", nil
	}
	var importing bool
	if t.projectID != "" {
		if err := q.QueryRow(ctx, "SELECT import_request_id IS NOT NULL FROM projects WHERE id=$1", t.projectID).Scan(&importing); err != nil {
			return nil, 0, "", err
		}
	}
	if part.AddToRecord {
		record = addPart(last.record, record)
	}
	problem := ""
	if importing {
		record.OmittedStates, problem = omittedStates(last.record, record)
	}
	return record, last.number, problem, nil
}

// addPart returns the saved record with the entries of a part.
func addPart(saved, added *linkv1.RecordMocksRequest) *linkv1.RecordMocksRequest {
	record := proto.CloneOf(saved)
	record.Commit = added.Commit
	if added.Note != "" {
		record.Note = added.Note
	}
	if added.DesignFile != "" {
		record.DesignFile = added.DesignFile
	}
	if added.PreviewSite != nil {
		record.PreviewSite = added.PreviewSite
	}
	record.Screens = addEntries(record.Screens, added.Screens, (*linkv1.MockScreenRecord).GetId, nil)
	record.Components = addEntries(record.Components, added.Components, (*linkv1.MockComponentRecord).GetId, func(old, new *linkv1.MockComponentRecord) {
		new.ScreenIds = allScreens(old.ScreenIds, new.ScreenIds)
	})
	record.Fields = addEntries(record.Fields, added.Fields, func(f *linkv1.MockFieldRecord) string {
		return f.GetEntity() + "\x00" + f.GetName()
	}, func(old, new *linkv1.MockFieldRecord) { new.ScreenIds = allScreens(old.ScreenIds, new.ScreenIds) })
	return record
}

// omittedStates returns the states of an earlier record that a new one leaves out. An import has
// agreed them, so a correction must not drop one silently. Naming the earlier state in renamed_from
// moves the agreement to the new name. The problem is present for a rename that would lose a state
// or that is unclear.
func omittedStates(last, record *linkv1.RecordMocksRequest) (omitted []*linkv1.MockOmittedState, problem string) {
	type key struct{ screen, name string }
	var agreed []key
	paths := map[key]string{}
	for _, screen := range last.Screens {
		for _, state := range screen.States {
			paths[key{screen.Id, state.Name}] = state.Path
			agreed = append(agreed, key{screen.Id, state.Name})
		}
	}
	for _, state := range last.OmittedStates {
		agreed = append(agreed, key{state.ScreenId, state.Name})
	}
	known, present, renamed := map[key]bool{}, map[key]bool{}, map[key]bool{}
	for _, k := range agreed {
		known[k] = true
	}
	for _, screen := range record.Screens {
		for _, state := range screen.States {
			present[key{screen.GetId(), state.GetName()}] = true
		}
	}
	for _, screen := range record.Screens {
		for _, state := range screen.States {
			from, to := key{screen.GetId(), state.GetRenamedFrom()}, key{screen.GetId(), state.GetName()}
			// A repeated record names a rename that already happened.
			if from.name == "" || !known[from] || present[from] {
				continue
			}
			if known[to] || renamed[from] {
				return nil, fmt.Sprintf("Screen %s cannot rename the state %q to %q. Each agreed state needs one new name that no other agreed state of the screen has. Nothing was saved.", from.screen, from.name, to.name)
			}
			renamed[from] = true
		}
	}
	// A new name that differs from a missing one only in its case is that state. Once both names were
	// saved they would be two agreed states, so an unclear correction is refused before that.
	corrected := map[key]bool{}
	for _, screen := range record.Screens {
		for _, state := range screen.States {
			if known[key{screen.GetId(), state.GetName()}] || state.GetRenamedFrom() != "" && renamed[key{screen.GetId(), state.GetRenamedFrom()}] {
				continue
			}
			var missing []key
			for _, k := range agreed {
				if k.screen == screen.GetId() && strings.EqualFold(k.name, state.GetName()) && !present[k] && !renamed[k] {
					missing = append(missing, k)
				}
			}
			if len(missing) == 0 {
				continue
			}
			from := missing[0]
			if len(missing) > 1 || corrected[from] || paths[from] != state.GetPath() {
				return nil, fmt.Sprintf("On screen %s, the new state %q differs only in case from the agreed state %q. Give the earlier name as renamed_from. Nothing was saved.", from.screen, state.GetName(), from.name)
			}
			corrected[from] = true
		}
	}
	for _, k := range agreed {
		if !present[k] && !renamed[k] && !corrected[k] {
			omitted = append(omitted, &linkv1.MockOmittedState{ScreenId: k.screen, Name: k.name})
		}
	}
	return omitted, ""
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

// recordMocks saves a record or a part of one. A record that was saved during the lookup of the
// paths is taken into account again, under the lock that the first attempt took.
func (s *Service) recordMocks(ctx context.Context, tx *store.Tx, work designWork, req *linkv1.RecordMocksRequest) (*linkv1.CallToolResponse, error) {
	c := work.c
	if err := checkPart(req); err != nil {
		return toolRefusal(err)
	}
	for {
		record, base, problem, err := combineMocks(ctx, tx, c.target, req)
		if err != nil {
			return nil, err
		}
		if problem != "" {
			return previewUnavailable(problem), nil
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
		var observed []string
		var catalogs map[string][]string
		if base > 0 && c.projectID != "" {
			observed, catalogs, err = board.AcceptedPreviewInputs(ctx, tx, c.projectID)
			if err != nil {
				return nil, err
			}
		}
		type resolvedPreview struct {
			registered, observed map[string]string
			catalogs             reviewCatalogs
		}
		// A part may need a new lookup if another team added screens.
		objects, err := outsideDesign(ctx, s, work, fmt.Sprintf("mocks-%d", base), preview, func(ctx context.Context) (resolvedPreview, error) {
			registered, err := s.resolveObjects(ctx, preview, record.Commit, paths)
			r := resolvedPreview{registered: registered}
			if err == nil && len(observed) > 0 {
				// An earlier dynamic load may no longer exist. Lose the optimization,
				// not the ability to register a corrected record.
				r.observed, _ = s.resolveInputObjects(ctx, preview, record.Commit, observed, false)
				r.catalogs = s.resolveCatalogs(ctx, preview, record.Commit, catalogs, r.observed)
			}
			return r, err
		}, "")
		if err != nil {
			return toolRefusal(err)
		}
		if objects == nil {
			return &linkv1.CallToolResponse{}, nil
		}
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
		result, err := saveMocks(ctx, tx, c, record, objects.registered)
		if err != nil {
			return nil, err
		}
		if err = board.SavePreviewFiles(ctx, tx, c.projectID, int(result.Revision), objects.observed, objects.catalogs.matches); err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RecordMocks{RecordMocks: result}}, nil
	}
}
