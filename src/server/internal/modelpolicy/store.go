package modelpolicy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

const Topic = "model_defaults"

var (
	invalid         = store.NewDomainError("The model policy request is invalid.")
	changed         = store.NewDomainError("Model settings changed elsewhere. Review the latest choices.")
	evidenceChanged = store.NewDomainError("The model preview changed. Review the latest choices.")
	denied          = store.NewDomainError("You do not have permission to change these model settings.")
	unauthenticated = store.NewDomainError("Sign in to continue.")
	missing         = store.NewDomainError("The model policy scope does not exist.")
)

type Querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}
type Inventory struct {
	Revision          string
	Placements        []md.Placement
	SignedInHarnesses []string
	ProfileRevisions  []string
}

// UsageState is an account-scoped eligibility snapshot supplied by the usage service.
type UsageState struct {
	Revision                   int64
	Blocks, BlocksContinuation func(time.Time, string) bool
}
type Options struct {
	Store               *store.Store
	Sessions            *auth.Sessions
	Follower            *store.Follower
	Shutdown            context.Context
	ServiceID           string
	Online              func(string) bool
	RequireRunnerPolicy bool
	ReadUsage           func(context.Context, Querier, string, string, string) (UsageState, bool, error)
	// Authorize must check current user authority within q's transaction. Nil uses owner sessions.
	Authorize func(context.Context, Querier, *v1.ModelDefaultsScope, bool) (string, error)
	// AuthorizeUser checks the granting identity's current scope permissions at consumption.
	AuthorizeUser func(context.Context, Querier, string, *v1.ModelDefaultsScope) error
	// ProcessBinding supplies an alternative authoritative process store when set.
	ProcessBinding func(context.Context, Querier, string, string, *v1.ModelResolution) error
	Inventory      func(context.Context, Querier) (Inventory, error)
	List           *md.List
}
type Service struct {
	taskChanged func(context.Context, *store.Tx, string) error
	appliedNote func(context.Context, *store.Tx, *v1.ModelOverrideGrant, *v1.ModelResolution) error
	options     Options
	list        *md.List
	active      atomic.Pointer[teamCatalog]
}

func New(options Options) *Service {
	if options.ServiceID == "" {
		options.ServiceID = "service"
	}
	l := options.List
	if l == nil {
		var err error
		l, err = selection.ShippedModelList()
		if err != nil {
			panic(err)
		}
	}
	return &Service{options: options, list: l}
}
func (s *Service) authorize(ctx context.Context, q Querier, target *v1.ModelDefaultsScope, write bool) (string, error) {
	if s.options.Authorize != nil {
		return s.options.Authorize(ctx, q, target, write)
	}
	verifier, ok := api.SessionVerifier(ctx)
	if !ok || s.options.Sessions == nil {
		return "", unauthenticated
	}
	var err error
	switch tx := q.(type) {
	case *store.Tx:
		err = s.options.Sessions.CheckInWrite(ctx, tx, verifier)
	case *store.ReadTx:
		err = s.options.Sessions.CheckInRead(ctx, tx, verifier)
	default:
		return "", denied
	}
	if errors.Is(err, auth.ErrNoSession) {
		return "", unauthenticated
	}
	if err != nil {
		return "", err
	}
	return "owner", nil
}
func (s *Service) checkScope(ctx context.Context, q Querier, target *v1.ModelDefaultsScope) (kind, id, project, repository string, err error) {
	kind, id = scopeKind(target)
	if id == "" || len(id) > 128 || strings.ContainsRune(id, 0) {
		err = invalid
		return
	}
	switch kind {
	case "service":
		if id != s.options.ServiceID {
			err = missing
		}
	case "project":
		project = id
		err = q.QueryRow(ctx, `SELECT repository_id FROM projects WHERE id=$1 AND NOT deleted`, id).Scan(&repository)
	case "repository":
		repository = id
		var found string
		err = q.QueryRow(ctx, `SELECT id FROM repositories WHERE id=$1 AND NOT removed`, id).Scan(&found)
	default:
		err = invalid
	}
	if errors.Is(err, pgx.ErrNoRows) {
		err = missing
	}
	return
}

// Lock serializes scope edits, migration, durable resolutions, recovery and reopening.
// Inventory tables are held stable only for durable operations; previews use repeatable reads.
func Lock(ctx context.Context, tx *store.Tx) error {
	var rev uint64
	return tx.QueryRow(ctx, `SELECT revision FROM service_settings WHERE id=1 FOR UPDATE`).Scan(&rev)
}
func readService(ctx context.Context, q Querier) (*v1.ServiceSettings, error) {
	var rev uint64
	var data []byte
	if err := q.QueryRow(ctx, `SELECT revision,settings FROM service_settings WHERE id=1`).Scan(&rev, &data); err != nil {
		return nil, err
	}
	out := &v1.ServiceSettings{}
	if err := proto.Unmarshal(data, out); err != nil {
		return nil, err
	}
	out.Revision = rev
	return out, nil
}
func (s *Service) readScope(ctx context.Context, q Querier, kind, id string) (*v1.ScopedModelOverrides, error) {
	out := &v1.ScopedModelOverrides{Scope: scopePB(kind, id)}
	if kind == "service" {
		record, err := readService(ctx, q)
		if err != nil {
			return nil, err
		}
		out.Revision = record.Revision
		out.ContextPolicy = record.GetModelDefaults().GetContextPolicy()
		out.GroupSlots = record.GetModelDefaults().GetGroupSlots()
		out.WorkOverrides = record.GetModelDefaults().GetWorkOverrides()
		var savedAt time.Time
		err = q.QueryRow(ctx, `SELECT author_user_id,saved_at,list_version FROM model_policy_edits WHERE scope_kind='service' AND scope_id=$1 ORDER BY revision DESC LIMIT 1`, id).Scan(&out.AuthorUserId, &savedAt, &out.SourceListVersion)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			out.SavedAt = timestamppb.New(savedAt)
		}
		return out, nil
	}
	var data []byte
	err := q.QueryRow(ctx, `SELECT revision,policy FROM model_default_scopes WHERE `+kind+`_id=$1`, id).Scan(&out.Revision, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	rev := out.Revision
	if err := proto.Unmarshal(data, out); err != nil {
		return nil, err
	}
	out.Scope = scopePB(kind, id)
	out.Revision = rev
	return out, nil
}
func (s *Service) load(ctx context.Context, q Querier, target *v1.ModelDefaultsScope, continuing bool) ([]*v1.ScopedModelOverrides, Inventory, string, string, error) {
	kind, id, project, repository, err := s.checkScope(ctx, q, target)
	if err != nil {
		return nil, Inventory{}, "", "", err
	}
	var scopes []*v1.ScopedModelOverrides
	for _, p := range [][2]string{{"project", project}, {"repository", repository}, {"service", s.options.ServiceID}} {
		if p[1] == "" {
			continue
		}
		v, err := s.readScope(ctx, q, p[0], p[1])
		if err != nil {
			return nil, Inventory{}, "", "", err
		}
		scopes = append(scopes, v)
	}
	_ = kind
	_ = id
	inventory, err := s.inventory(ctx, q, continuing)
	return scopes, inventory, project, repository, err
}
func sources(scopes []*v1.ScopedModelOverrides, inv Inventory, version string) *v1.ModelSourceRevisions {
	out := &v1.ModelSourceRevisions{ListVersion: version, InventoryRevision: inv.Revision, ProfileRevisions: inv.ProfileRevisions}
	for _, s := range scopes {
		kind, _ := scopeKind(s.Scope)
		switch kind {
		case "service":
			out.ServiceRevision = s.Revision
		case "project":
			out.ProjectRevision = s.Revision
		case "repository":
			out.RepositoryRevision = s.Revision
		}
	}
	return out
}
func (s *Service) saveScope(ctx context.Context, tx *store.Tx, next *v1.ScopedModelOverrides, initialSnapshot string, ack *string) error {
	if next.ContextPolicy != nil && !validContextPolicy(next.ContextPolicy) {
		return invalid
	}
	kind, id := scopeKind(next.Scope)
	data, err := proto.Marshal(next)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO model_policy_edits(scope_kind,scope_id,revision,author_user_id,list_version,policy) VALUES($1,$2,$3,$4,$5,$6)`, kind, id, next.Revision, next.AuthorUserId, next.SourceListVersion, data); err != nil {
		return err
	}
	if kind == "service" {
		record, err := readService(ctx, tx)
		if err != nil {
			return err
		}
		old := record.ModelDefaults
		if old == nil {
			old = &v1.ModelDefaults{}
		}
		old.ContextPolicy = next.ContextPolicy
		old.GroupSlots = next.GroupSlots
		old.WorkOverrides = next.WorkOverrides
		if initialSnapshot != "" {
			old.InitialSignInSnapshotId = initialSnapshot
		}
		if ack != nil {
			old.AcknowledgedListVersion = *ack
		}
		record.ModelDefaults = old
		record.GitMessages = gitCompatibility(old)
		record.Revision = 0
		data, err = proto.Marshal(record)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE service_settings SET revision=$1,settings=$2 WHERE id=1`, next.Revision, data); err != nil {
			return err
		}
		if err = tx.RecordOnce(store.ChangeRef{Topic: "service_settings", Key: "settings", Change: store.Saved}); err != nil {
			return err
		}
	} else {
		_, err = tx.Exec(ctx, `INSERT INTO model_default_scopes (`+kind+`_id,revision,policy) VALUES($1,$2,$3) ON CONFLICT (`+kind+`_id) DO UPDATE SET revision=excluded.revision,policy=excluded.policy`, id, next.Revision, data)
		if err != nil {
			return err
		}
		if err = tx.RecordOnce(store.ChangeRef{Topic: kind + "s", Key: id, Change: store.Saved}); err != nil {
			return err
		}
	}
	return tx.RecordOnce(store.ChangeRef{Topic: Topic, Key: kind + ":" + id, Change: store.Saved})
}
func gitCompatibility(d *v1.ModelDefaults) *v1.GitMessagesModel {
	var l *v1.ModelLadder
	for _, g := range d.GetGroupSlots() {
		if g.GetGroup() == v1.ModelDefaultGroup_MODEL_DEFAULT_GROUP_SMALL_JOBS {
			l = g.Ladder
		}
	}
	for _, w := range d.GetWorkOverrides() {
		if w.GetKey().GetWorkKind() == v1.ModelWorkKind_MODEL_WORK_KIND_GIT_MESSAGES {
			l = w.Ladder
		}
	}
	if len(l.GetRungs()) == 0 {
		return nil
	}
	s := l.Rungs[0].GetSelection()
	out := &v1.GitMessagesModel{Harness: s.GetHarness(), ModelId: s.GetModelId()}
	if s.GetEffortId() != "" {
		out.EffortId = proto.String(s.GetEffortId())
	}
	return out
}
func publicError(err error) error {
	if err == nil {
		return nil
	}
	var ce *connect.Error
	if errors.As(err, &ce) {
		return err
	}
	code := connect.CodeInternal
	switch {
	case errors.Is(err, invalid), errors.Is(err, store.ErrInvalidRequestKey):
		code = connect.CodeInvalidArgument
	case errors.Is(err, changed):
		code = connect.CodeAborted
	case errors.Is(err, evidenceChanged), errors.Is(err, ErrAssignment):
		code = connect.CodeFailedPrecondition
	case errors.Is(err, denied):
		code = connect.CodePermissionDenied
	case errors.Is(err, unauthenticated):
		code = connect.CodeUnauthenticated
	case errors.Is(err, missing):
		code = connect.CodeNotFound
	case errors.Is(err, store.ErrRequestKeyConflict):
		code = connect.CodeAlreadyExists
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		code = connect.CodeFailedPrecondition
	}
	if code == connect.CodeInternal {
		return connect.NewError(code, fmt.Errorf("The model policy operation could not be completed."))
	}
	return connect.NewError(code, err)
}

// Refusal reports policy failures that an agent tool can safely show and receipt.
func Refusal(err error) bool {
	return errors.Is(err, ErrAssignment) || errors.Is(err, invalid) || errors.Is(err, denied) || errors.Is(err, missing)
}
