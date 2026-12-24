package workflow

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// An approved suggestion is a version of a profile like every other edit. This file saves such a
// version, and follows a suggestion from the version that brought it to the runs that received it.

// receiversShown bounds the receivers of one change in a reply. The reply also carries their number,
// and a request for one change reads the next ones.
const receiversShown = 20

const (
	sentenceNotAProfile  = "Only an agent profile takes a suggestion."
	sentencePromptUnused = "No start of this agent carries the prompt of its profile."
	sentenceNoChange     = "The profile has no change."
	sentenceNotCarried   = "The profile does not have this change any more."
	sentenceStillThere   = "The text of the suggestion is still in the instructions."
	sentenceNotEarlier   = "The content is not the one of the earlier version."
	sentenceDecideFirst  = "A proposed version of this profile waits for your decision. Decide it first."
	sentenceNotCommitted = "The version is not in a commit yet. Commit its files, and read the repository's definitions."
	sentenceNotWaiting   = "The version does not wait for a commit."
)

// waits reports whether a version is a change in Studio that no commit of its repository has yet.
func (d stored) waits() bool { return d.state == stateProposed && d.commit == "" }

// current returns the newest approved version, or nil.
func current(versions []stored) *stored {
	i := slices.IndexFunc(versions, func(d stored) bool { return d.state == stateApproved })
	if i < 0 {
		return nil
	}
	return &versions[i]
}

// baseOf names the version that the next version of a definition starts from: its current one, or for
// the first version of a profile the current one of the next scope.
func baseOf(ctx context.Context, q RowsQuerier, k definitionKey, versions []stored) (*webv1.DefinitionVersionRef, error) {
	if d := current(versions); d != nil {
		return &webv1.DefinitionVersionRef{Ref: refOf(k.kind, k.scope, k.repositoryID, k.id), Version: d.version}, nil
	}
	if k.kind != "agent" {
		return nil, nil
	}
	p, found, err := findProfile(ctx, q, "", k.id)
	if err != nil || !found {
		return nil, err
	}
	return &webv1.DefinitionVersionRef{Ref: p.ref(), Version: p.version}, nil
}

// draftBase returns the profile that the next change starts from. A change of a repository that waits
// for its commit is part of the next change. Another proposed version is refused, because the owner
// has not read it.
func draftBase(ctx context.Context, q RowsQuerier, k definitionKey, versions []stored) (pinnedProfile, error) {
	if k.kind != "agent" {
		return pinnedProfile{}, refuse(connect.CodeInvalidArgument, sentenceNotAProfile)
	}
	if slices.Contains([]string{ProfileGlobalChat, ProfileStarterChat, ProfileArchitecture}, k.id) {
		return pinnedProfile{}, refuse(connect.CodeFailedPrecondition, sentencePromptUnused)
	}
	for _, d := range versions {
		if d.state == stateProposed && !d.waits() {
			return pinnedProfile{}, refuse(connect.CodeFailedPrecondition, sentenceDecideFirst)
		}
		if d.state == stateApproved || d.waits() {
			p, err := parseProfile(d.body)
			return pinnedProfile{profile: p, scope: d.scope, repo: d.repositoryID, version: d.version, body: d.body}, err
		}
	}
	p, found, err := findProfile(ctx, q, "", k.id)
	if err == nil && !found {
		err = refuse(connect.CodeNotFound, sentenceNotFound)
	}
	return p, err
}

// saveChange stores the next version of a profile for a cause. A global profile gets an approved
// version. A repository's profile gets a proposed one, which takes effect when the owner approves it
// as a commit of the repository has it.
func (s *Service) saveChange(ctx context.Context, tx *store.Tx, k definitionKey, req *webv1.SaveDefinitionRequest, next stored, versions []stored) error {
	base, err := draftBase(ctx, tx, k, versions)
	if err != nil {
		return err
	}
	own := uint32(0)
	if base.scope == k.scope {
		own = base.version
	}
	sum := sha256.Sum256(base.body)
	if own != req.GetBaseVersion() || !bytes.Equal(sum[:], req.GetBaseSha256()) {
		return refuse(connect.CodeAborted, sentenceChanged)
	}
	baseRef := &webv1.DefinitionVersionRef{Ref: base.ref(), Version: base.version}
	cause := proto.CloneOf(req.GetCause())
	same := bytes.Equal(next.sum, sum[:])
	switch c := cause.GetCause().(type) {
	case *webv1.DefinitionCause_Suggestion:
		if same {
			return refuse(connect.CodeInvalidArgument, sentenceNoChange)
		}
		if s.ApplySuggestion == nil {
			return refuse(connect.CodeUnimplemented, sentenceInvalidRequest)
		}
		if c.Suggestion.ReportIds, err = s.ApplySuggestion(ctx, tx, c.Suggestion.GetId(), c.Suggestion.GetText()); err != nil {
			return err
		}
	case *webv1.DefinitionCause_Withdraws:
		if err := checkWithdrawal(ctx, tx, c.Withdraws, versionKeyOf(baseRef), next.body); err != nil {
			return err
		}
		if same {
			return refuse(connect.CodeInvalidArgument, sentenceNoChange)
		}
	case *webv1.DefinitionCause_RevertsTo:
		if same {
			return refuse(connect.CodeInvalidArgument, sentenceNoChange)
		}
		if !slices.ContainsFunc(versions, func(d stored) bool {
			return d.version == c.RevertsTo && d.state != stateRevoked && bytes.Equal(d.sum, next.sum)
		}) {
			return refuse(connect.CodeInvalidArgument, sentenceNotEarlier)
		}
	default:
		return refuse(connect.CodeInvalidArgument, sentenceInvalidRequest)
	}
	next.origin, next.before = &webv1.DefinitionOrigin{Cause: cause, Base: baseRef}, base.body
	if k.scope == "repository" {
		next.state = stateProposed
		if err := refuseProposed(ctx, tx, k); err != nil {
			return err
		}
	}
	return insertVersion(ctx, tx, next)
}

// checkWithdrawal refuses the withdrawal of a change that the base does not have, and one whose text
// is still in the next version.
func checkWithdrawal(ctx context.Context, q RowsQuerier, withdraws *webv1.DefinitionVersionRef, base versionKey, body []byte) error {
	all, err := readLineage(ctx, q)
	if err != nil {
		return err
	}
	of, err := keyOf(withdraws.GetRef())
	if err != nil {
		return err
	}
	gone := versionKey{of, withdraws.GetVersion()}
	carried := all.carried(base)
	held, err := all.holds(ctx, q, base, gone)
	if err != nil {
		return err
	}
	if !held || !slices.Contains(carried, gone) {
		return refuse(connect.CodeFailedPrecondition, sentenceNotCarried)
	}
	change, err := all.read(ctx, q, gone)
	if err != nil || change.added == "" {
		return err
	}
	// The same words stay when the instructions had them before, or when another change brought them too.
	stays := strings.Count(change.before, change.added)
	for _, k := range carried {
		if k == gone {
			continue
		}
		other, err := all.read(ctx, q, k)
		if err != nil {
			return err
		}
		stays += strings.Count(other.added, change.added)
	}
	next, err := parseProfile(body)
	if err != nil {
		return err
	}
	if strings.Count(next.GetPrompt(), change.added) > stays {
		return refuse(connect.CodeFailedPrecondition, sentenceStillThere)
	}
	return nil
}

// refuseProposed ends the proposed versions of a repository's definition, because only the newest
// content waits.
func refuseProposed(ctx context.Context, tx *store.Tx, k definitionKey) error {
	_, err := tx.Exec(ctx, `UPDATE definitions SET state = 'rejected'
WHERE kind = $1 AND scope = 'repository' AND repository_id = $2 AND id = $3 AND state = 'proposed'`, k.kind, k.repositoryID, k.id)
	return err
}

// fileEdits returns the edit of a repository's files that a profile makes over the current version.
func fileEdits(k definitionKey, profile *webv1.AgentProfile, before *stored) ([]*webv1.DefinitionFile, error) {
	if k.scope != "repository" || k.kind != "agent" {
		return nil, nil
	}
	files, err := repositoryFiles(k, profile, nil)
	if err != nil {
		return nil, err
	}
	var old []repositoryFile
	if before != nil {
		p, err := parseProfile(before.body)
		if err != nil {
			return nil, err
		}
		if old, err = repositoryFiles(k, p, nil); err != nil {
			return nil, err
		}
	}
	var edits []*webv1.DefinitionFile
	for i, f := range files {
		edit := &webv1.DefinitionFile{Path: ".lgtm/" + f.name, Content: string(f.body)}
		if old != nil {
			if bytes.Equal(old[i].body, f.body) {
				continue
			}
			edit.Before = proto.String(string(old[i].body))
		}
		edits = append(edits, edit)
	}
	return edits, nil
}

// WriteDefinitionFiles writes the files of a waiting version into the repository's main checkout.
func (w *Workflows) WriteDefinitionFiles(ctx context.Context, req *connect.Request[webv1.WriteDefinitionFilesRequest]) (*connect.Response[webv1.WriteDefinitionFilesResponse], error) {
	k, err := keyOf(req.Msg.GetRef())
	if err != nil {
		return nil, err
	}
	w.saves.Lock()
	defer w.saves.Unlock()
	var versions []stored
	if err := w.service.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		versions, err = readVersions(ctx, tx, k)
		return err
	}); err != nil {
		return nil, err
	}
	if len(versions) == 0 || versions[0].version != req.Msg.GetVersion() || !versions[0].waits() {
		return nil, refuse(connect.CodeFailedPrecondition, sentenceNotWaiting)
	}
	profile, err := parseProfile(versions[0].body)
	if err != nil {
		return nil, refuse(connect.CodeInternal, err.Error())
	}
	if err := w.writeFiles(ctx, k, current(versions), profile, versions[0].body); err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.WriteDefinitionFilesResponse{}), nil
}

// versionKey names one version of a definition.
type versionKey struct {
	definitionKey
	version uint32
}

func versionKeyOf(ref *webv1.DefinitionVersionRef) versionKey {
	r := ref.GetRef()
	return versionKey{definitionKey{"agent", scopeColumn(r.GetScope()), r.GetRepositoryId(), r.GetId()}, ref.GetVersion()}
}

type lineageVersion struct {
	key    versionKey
	name   string
	sum    []byte
	state  string
	origin *webv1.DefinitionOrigin
	at     time.Time
}

// lineage holds the versions of every profile. It reads their instructions only where it compares them.
type lineage struct {
	versions map[definitionKey][]lineageVersion // newest first
	known    map[versionKey][]versionKey
	texts    map[definitionKey]map[uint32]versionText
}

// versionText holds the instructions of a version. A version that brought a suggestion also has the
// instructions before it, and the text that it added.
type versionText struct{ prompt, before, added string }

func readLineage(ctx context.Context, q RowsQuerier) (lineage, error) {
	l := lineage{versions: map[definitionKey][]lineageVersion{}, known: map[versionKey][]versionKey{}, texts: map[definitionKey]map[uint32]versionText{}}
	rows, err := q.Query(ctx, `SELECT scope, repository_id, id, version, name, sha256, state, origin, saved_at FROM definitions
WHERE kind = 'agent' ORDER BY scope, repository_id, id, version DESC`)
	if err != nil {
		return l, err
	}
	defer rows.Close()
	for rows.Next() {
		v := lineageVersion{key: versionKey{definitionKey: definitionKey{kind: "agent"}}}
		var version int32
		var origin []byte
		if err := rows.Scan(&v.key.scope, &v.key.repositoryID, &v.key.id, &version, &v.name, &v.sum, &v.state, &origin, &v.at); err != nil {
			return l, err
		}
		v.key.version = uint32(version)
		if v.origin, err = parseOrigin(origin); err != nil {
			return l, err
		}
		l.versions[v.key.definitionKey] = append(l.versions[v.key.definitionKey], v)
	}
	return l, rows.Err()
}

func (l lineage) find(k versionKey) *lineageVersion {
	list := l.versions[k.definitionKey]
	i := slices.IndexFunc(list, func(v lineageVersion) bool { return v.key.version == k.version })
	if i < 0 {
		return nil
	}
	return &list[i]
}

// read returns the instructions of a version. It reads those of all versions of the profile at once.
func (l lineage) read(ctx context.Context, q RowsQuerier, k versionKey) (versionText, error) {
	if texts, ok := l.texts[k.definitionKey]; ok {
		return texts[k.version], nil
	}
	rows, err := q.Query(ctx, `SELECT version, body, before_body FROM definitions
WHERE kind = 'agent' AND scope = $1 AND repository_id = $2 AND id = $3`, k.scope, k.repositoryID, k.id)
	if err != nil {
		return versionText{}, err
	}
	defer rows.Close()
	texts := map[uint32]versionText{}
	for rows.Next() {
		var version int32
		var body, before []byte
		if err := rows.Scan(&version, &body, &before); err != nil {
			return versionText{}, err
		}
		p, err := parseProfile(body)
		if err != nil {
			return versionText{}, err
		}
		text := versionText{prompt: p.GetPrompt()}
		v := l.find(versionKey{k.definitionKey, uint32(version)})
		if s := v.origin.GetCause().GetSuggestion(); s != nil && len(before) > 0 {
			old, err := parseProfile(before)
			if err != nil {
				return versionText{}, err
			}
			text.before = old.GetPrompt()
			text.added = addedText(text.before, text.prompt, s.GetText())
		}
		texts[uint32(version)] = text
	}
	l.texts[k.definitionKey] = texts
	return texts[k.version], rows.Err()
}

// addedText returns the text by which later instructions are known to have a suggestion: the
// suggestion itself, or the part that the owner wrote instead of it. It is empty when the change
// added nothing to the instructions.
func addedText(before, after, suggestion string) string {
	if suggestion = strings.TrimSpace(suggestion); suggestion != "" && strings.Count(after, suggestion) > strings.Count(before, suggestion) {
		return suggestion
	}
	start, end := 0, 0
	for start < min(len(before), len(after)) && before[start] == after[start] {
		start++
	}
	for end < min(len(before), len(after))-start && before[len(before)-1-end] == after[len(after)-1-end] {
		end++
	}
	return strings.TrimSpace(after[start : len(after)-end])
}

// holds reports whether the instructions of a version have the text of a change that its lineage has.
// An ordinary edit can take the text out.
func (l lineage) holds(ctx context.Context, q RowsQuerier, version, change versionKey) (bool, error) {
	brought, err := l.read(ctx, q, change)
	if err != nil {
		return false, err
	}
	text, err := l.read(ctx, q, version)
	return err == nil && strings.Contains(text.prompt, brought.added), err
}

// carried returns the versions whose suggestions a version still has. A version starts with those of
// its base. A version with the content of an earlier one, such as the owner's revert in Git, has those
// of that one. Each step leads to a lower version or to a global profile, so it ends.
func (l lineage) carried(k versionKey) []versionKey {
	v := l.find(k)
	if v == nil {
		return nil
	}
	if known, ok := l.known[k]; ok {
		return known
	}
	var list []versionKey
	switch c := v.origin.GetCause().GetCause().(type) {
	case *webv1.DefinitionCause_RevertsTo:
		list = l.carried(versionKey{k.definitionKey, c.RevertsTo})
	case *webv1.DefinitionCause_Suggestion:
		list = append(slices.Clone(l.carried(versionKeyOf(v.origin.GetBase()))), k)
	case *webv1.DefinitionCause_Withdraws:
		gone := versionKeyOf(c.Withdraws)
		list = slices.DeleteFunc(slices.Clone(l.carried(versionKeyOf(v.origin.GetBase()))), func(k versionKey) bool { return k == gone })
	default:
		base := versionKeyOf(v.origin.GetBase())
		for _, earlier := range l.versions[k.definitionKey] {
			if earlier.key.version < k.version && bytes.Equal(earlier.sum, v.sum) {
				base = earlier.key
				break
			}
		}
		list = l.carried(base)
	}
	l.known[k] = list
	return list
}

// ListSuggestedChanges lists every suggestion that a version of a profile carried or proposes.
func (w *Workflows) ListSuggestedChanges(ctx context.Context, req *connect.Request[webv1.ListSuggestedChangesRequest]) (*connect.Response[webv1.ListSuggestedChangesResponse], error) {
	response := &webv1.ListSuggestedChangesResponse{}
	if err := w.service.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		all, err := readLineage(ctx, tx)
		if err != nil {
			return err
		}
		received, err := readReceivers(ctx, tx)
		if err != nil {
			return err
		}
		response.Changes = nil
		repository := req.Msg.GetRepositoryId()
		for k, versions := range all.versions {
			if repository == "" || k.scope == "global" || k.repositoryID == repository {
				changes, err := all.changesOf(ctx, tx, versions, received)
				if err != nil {
					return err
				}
				response.Changes = append(response.Changes, changes...)
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	offset := 0
	if req.Msg.Ref != nil {
		offset = int(req.Msg.GetReceiverOffset())
		response.Changes = slices.DeleteFunc(response.Changes, func(c *webv1.SuggestedChange) bool {
			return !proto.Equal(c.Ref, req.Msg.Ref) || !proto.Equal(c.Change, req.Msg.Change)
		})
	}
	for _, c := range response.Changes {
		from := min(offset, len(c.Receivers))
		c.Receivers = c.Receivers[from:min(len(c.Receivers), from+receiversShown)]
	}
	slices.SortFunc(response.Changes, func(a, b *webv1.SuggestedChange) int {
		return cmp.Or(b.SavedAt.AsTime().Compare(a.SavedAt.AsTime()), cmp.Compare(a.Ref.GetId(), b.Ref.GetId()),
			cmp.Compare(a.Ref.GetScope(), b.Ref.GetScope()), cmp.Compare(a.Ref.GetRepositoryId(), b.Ref.GetRepositoryId()))
	})
	return connect.NewResponse(response), nil
}

// changesOf returns the changes of one profile, of which versions are all versions, newest first. A
// version has a change, and its runs received it, only while its instructions have the text.
func (l lineage) changesOf(ctx context.Context, q RowsQuerier, versions []lineageVersion, received map[versionKey][]*webv1.SuggestedChangeReceiver) ([]*webv1.SuggestedChange, error) {
	var changes []*webv1.SuggestedChange
	byKey := map[versionKey]*webv1.SuggestedChange{}
	approved := false
	for _, v := range versions {
		state := webv1.SuggestedChangeState_SUGGESTED_CHANGE_STATE_ENDED
		switch {
		case v.state == stateApproved && !approved:
			state, approved = webv1.SuggestedChangeState_SUGGESTED_CHANGE_STATE_ACTIVE, true
		case v.state == stateProposed && !approved:
			state = webv1.SuggestedChangeState_SUGGESTED_CHANGE_STATE_PROPOSED
		}
		for _, k := range l.carried(v.key) {
			c := byKey[k]
			if c == nil {
				brought := l.find(k)
				c = &webv1.SuggestedChange{Ref: refOf("agent", v.key.scope, v.key.repositoryID, v.key.id), ProfileName: versions[0].name,
					Change:     &webv1.DefinitionVersionRef{Ref: refOf("agent", k.scope, k.repositoryID, k.id), Version: k.version},
					Suggestion: brought.origin.GetCause().GetSuggestion(), SavedAt: timestamppb.New(brought.at),
					State: webv1.SuggestedChangeState_SUGGESTED_CHANGE_STATE_ENDED}
				byKey[k] = c
				changes = append(changes, c)
			}
			if state == webv1.SuggestedChangeState_SUGGESTED_CHANGE_STATE_ENDED && len(received[v.key]) == 0 {
				continue
			}
			held, err := l.holds(ctx, q, v.key, k)
			if err != nil {
				return nil, err
			}
			if !held {
				continue
			}
			// A change that a waiting version keeps is in force while the current version has it.
			if state == webv1.SuggestedChangeState_SUGGESTED_CHANGE_STATE_ACTIVE || c.State == webv1.SuggestedChangeState_SUGGESTED_CHANGE_STATE_ENDED {
				c.State = state
			}
			c.Receivers = append(c.Receivers, received[v.key]...)
		}
	}
	for _, c := range changes {
		c.Received = uint32(len(c.Receivers))
		slices.SortFunc(c.Receivers, func(a, b *webv1.SuggestedChangeReceiver) int {
			return cmp.Or(b.ReceivedAt.AsTime().Compare(a.ReceivedAt.AsTime()), cmp.Compare(a.ProjectId, b.ProjectId), cmp.Compare(a.AgentId, b.AgentId))
		})
	}
	return changes, nil
}

// readReceivers returns the runs and the conversations that received each version of a profile.
func readReceivers(ctx context.Context, q RowsQuerier) (map[versionKey][]*webv1.SuggestedChangeReceiver, error) {
	rows, err := q.Query(ctx, `
SELECT p.profile_scope, p.profile_repository_id, p.profile_id, p.profile_version, p.received_at, r.project_id, r.number, '', coalesce(j.name, '')
FROM workflow_run_agents p JOIN workflow_runs r ON r.id = p.run_id LEFT JOIN projects j ON j.id = r.project_id
WHERE p.received_at IS NOT NULL AND p.profile_version > 0
UNION ALL
SELECT w.profile_scope, w.profile_repository_id, w.profile_id, w.profile_version, w.received_at, '', 0, w.agent_id, coalesce(a.name, '')
FROM workflow_assignments w LEFT JOIN agents a ON a.id = w.agent_id
WHERE w.run_id IS NULL AND w.received_at IS NOT NULL AND w.profile_version > 0
ORDER BY 5`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := map[versionKey][]*webv1.SuggestedChangeReceiver{}
	for rows.Next() {
		k := versionKey{definitionKey: definitionKey{kind: "agent"}}
		r := &webv1.SuggestedChangeReceiver{}
		var version, number int32
		var at time.Time
		if err := rows.Scan(&k.scope, &k.repositoryID, &k.id, &version, &at, &r.ProjectId, &number, &r.AgentId, &r.Name); err != nil {
			return nil, err
		}
		k.version, r.ProfileVersion, r.RunNumber, r.ReceivedAt = uint32(version), uint32(version), uint32(number), timestamppb.New(at)
		// Two places of one run can use the same profile. The run counts once.
		if !slices.ContainsFunc(list[k], func(o *webv1.SuggestedChangeReceiver) bool {
			return r.ProjectId != "" && o.ProjectId == r.ProjectId && o.RunNumber == r.RunNumber
		}) {
			list[k] = append(list[k], r)
		}
	}
	return list, rows.Err()
}

// Received records that an agent opened its session with the profile that its assignment pinned. Only
// the first session of a run's place, or of a conversation, counts.
func (s *Service) Received(ctx context.Context, tx *store.Tx, agentID string) error {
	at := s.now()
	if _, err := tx.Exec(ctx, `UPDATE workflow_run_agents SET received_at = $2 WHERE received_at IS NULL AND EXISTS (
    SELECT 1 FROM workflow_assignments w WHERE w.agent_id = $1 AND w.run_id = workflow_run_agents.run_id AND w.place = workflow_run_agents.place)`, agentID, at); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "UPDATE workflow_assignments SET received_at = $2 WHERE agent_id = $1 AND run_id IS NULL AND received_at IS NULL", agentID, at)
	return err
}

func parseOrigin(raw []byte) (*webv1.DefinitionOrigin, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	origin := &webv1.DefinitionOrigin{}
	return origin, proto.Unmarshal(raw, origin)
}
