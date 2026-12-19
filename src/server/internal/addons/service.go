// Package addons manages the Studio owner's catalog and Home layouts.
// The public projections and private source locations commit in the same transaction.
package addons

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	rpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault"
	"google.golang.org/protobuf/proto"
)

//go:embed migrations/*.sql
var migrations embed.FS

func Migrations() store.Migrations {
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		panic(err)
	}
	return store.Migrations{Part: "addons", Files: files}
}

type FolderClient interface {
	AddonFolder(context.Context, string, string, string, string) (*web.Manifest, error)
}

var _ rpc.AddonServiceHandler = (*Service)(nil)
var _ rpc.HomeServiceHandler = (*Service)(nil)

type Service struct {
	db         *store.Store
	sessions   *auth.Sessions
	follower   *store.Follower
	shutdown   context.Context
	folders    FolderClient
	secrets    vault.Backend
	indexURL   string
	refreshing atomic.Bool
	changes    atomic.Uint64
}

func New(db *store.Store, sessions *auth.Sessions, follower *store.Follower, shutdown context.Context, folders FolderClient, secrets vault.Backend, indexURL string) *Service {
	return &Service{db: db, sessions: sessions, follower: follower, shutdown: shutdown, folders: folders, secrets: secrets, indexURL: indexURL}
}

const topic = "addons"

type source struct {
	Origin, Machine, Path, Commit, Digest, Published, Tag string
	// A pending revision never changes the manifest visible to a running widget.
	Pending, Raw []byte
}
type approval struct {
	Digest, Session, Action, Grant string
	Until                          time.Time
}
type caller struct {
	ID, Name, Hash        string
	Permissions, Projects []string
	Created, LastUsed     time.Time
}
type privateState struct {
	IndexDigest string
	Sources     map[string]source
	Plans       map[string]approval
	Keys        map[string]string
	Garbage     []string
	Callers     []caller
	Defaults    map[string]bool
	Voices      map[string]*voiceChoices `json:",omitempty"`
}
type state struct {
	privateState
	catalog  *web.AddonCatalog
	centers  []*web.CommandCenter
	revision int64
}

func (d *state) find(id string) *web.Addon {
	for _, a := range d.catalog.Addons {
		if a.Id == id {
			return a
		}
	}
	return nil
}
func read(ctx context.Context, q machines.Querier) (*state, error) {
	d := &state{privateState: privateState{Sources: map[string]source{}, Plans: map[string]approval{}, Keys: map[string]string{}, Defaults: map[string]bool{}}, catalog: &web.AddonCatalog{Index: &web.AddonIndex{State: "missing"}}}
	var data, layouts, meta []byte
	if err := q.QueryRow(ctx, "SELECT revision,catalog,centers,private_state FROM studio_addons WHERE id=1").Scan(&d.revision, &data, &layouts, &meta); err != nil {
		return nil, err
	}
	if len(data) > 0 {
		if err := proto.Unmarshal(data, d.catalog); err != nil {
			return nil, err
		}
		var centers web.CommandCenters
		if err := proto.Unmarshal(layouts, &centers); err != nil {
			return nil, err
		}
		d.centers = centers.Centers
		if err := json.Unmarshal(meta, &d.privateState); err != nil {
			return nil, err
		}
	}
	// Seed a new built-in once. A deliberate removal or turn-off survives upgrades.
	all := append(builtins(), activityDashboard(), mcpService())
	for _, b := range append(all, voiceAddons()...) {
		if cur := d.find(b.Id); cur != nil {
			if !cur.Shipped {
				return nil, errors.New("reserved add-on identifier")
			}
			if d.Defaults[b.Id] {
				b.Installed = cur.Installed
			}
			if b.Installed != nil {
				b.Installed.Version = b.Manifest.Version
			}
			proto.Reset(cur)
			proto.Merge(cur, b)
		} else {
			d.catalog.Addons = append(d.catalog.Addons, b)
		}
		d.Defaults[b.Id] = true
	}
	for id, p := range d.Plans {
		if !time.Now().Before(p.Until) {
			delete(d.Plans, id)
			if a := d.find(id); a != nil && !a.Listed && a.Installed == nil {
				d.drop(id)
			}
		}
	}
	d.derive()
	return d, nil
}
func (d *state) save(ctx context.Context, tx *store.Tx) error {
	d.derive()
	layout := homeSnapshot(d.catalog, d.centers)
	data, err := proto.Marshal(d.catalog)
	if err != nil {
		return err
	}
	centers, err := proto.Marshal(&web.CommandCenters{Centers: layout.Centers})
	if err != nil {
		return err
	}
	meta, err := json.Marshal(d.privateState)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "UPDATE studio_addons SET catalog=$1,centers=$2,private_state=$3 WHERE id=1", data, centers, meta); err != nil {
		return err
	}
	return tx.Record(store.ChangeRef{Topic: topic, Key: "owner", Change: store.Saved})
}
func bad(message string) error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(message))
}
func refused(message string) error {
	return connect.NewError(connect.CodeFailedPrecondition, errors.New(message))
}
func missing() error {
	return connect.NewError(connect.CodeNotFound, errors.New("The add-on is no longer available."))
}
func public(err error) error {
	if err == nil {
		return nil
	}
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	if errors.Is(err, auth.ErrNoSession) {
		return connect.NewError(connect.CodeUnauthenticated, auth.ErrNoSession)
	}
	return connect.NewError(connect.CodeUnavailable, errors.New("Studio could not access the add-on store."))
}
func (s *Service) snapshot(ctx context.Context) (*state, error) {
	var d *state
	err := s.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		d, err = read(ctx, tx)
		return err
	})
	return d, public(err)
}

// A change never performs network or filesystem work while holding the writer lock.
func (s *Service) change(ctx context.Context, fn func(*state) error) error {
	defer s.changes.Add(1)
	var denial error
	err := s.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if v, ok := api.SessionVerifier(ctx); ok && s.sessions != nil {
			if err := s.sessions.CheckInWrite(ctx, tx, v); err != nil {
				denial = public(err)
				return err
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE studio_addons SET revision=revision+1 WHERE id=1"); err != nil {
			return err
		}
		d, err := read(ctx, tx)
		if err != nil {
			return err
		}
		if denial = fn(d); denial != nil {
			return denial
		}
		return d.save(ctx, tx)
	})
	if denial != nil {
		return public(denial)
	}
	return public(err)
}
func randomID() string                   { var b [32]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func hash(data []byte) string            { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }
func session(ctx context.Context) string { v, _ := api.SessionVerifier(ctx); return hash(v[:]) }

func (s *Service) SaveCommandCenter(ctx context.Context, r *connect.Request[web.SaveCommandCenterRequest]) (*connect.Response[web.SaveCommandCenterResponse], error) {
	if r.Msg.Center == nil {
		return nil, bad("Choose a command center.")
	}
	err := s.change(ctx, func(d *state) error {
		saved, err := saveCenter(d.catalog, homeSnapshot(d.catalog, d.centers).Centers, r.Msg.Center)
		d.centers = saved
		return err
	})
	return connect.NewResponse(&web.SaveCommandCenterResponse{}), err
}
func (s *Service) CreateCommandCenter(ctx context.Context, r *connect.Request[web.CreateCommandCenterRequest]) (*connect.Response[web.CreateCommandCenterResponse], error) {
	key := "own/" + randomID()[:24]
	err := s.change(ctx, func(d *state) error {
		saved, err := createCenter(d.catalog, homeSnapshot(d.catalog, d.centers).Centers, r.Msg.Name, key)
		d.centers = saved
		return err
	})
	return connect.NewResponse(&web.CreateCommandCenterResponse{Key: key}), err
}
func (s *Service) DeleteCommandCenter(ctx context.Context, r *connect.Request[web.DeleteCommandCenterRequest]) (*connect.Response[web.DeleteCommandCenterResponse], error) {
	err := s.change(ctx, func(d *state) error {
		saved, err := deleteCenter(d.centers, r.Msg.Key)
		d.centers = saved
		return err
	})
	return connect.NewResponse(&web.DeleteCommandCenterResponse{}), err
}
func (d *state) drop(id string) {
	d.catalog.Addons = slices.DeleteFunc(d.catalog.Addons, func(a *web.Addon) bool { return a.Id == id })
	delete(d.Sources, id)
	delete(d.Plans, id)
}
