package agents

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/terminals"
)

// manyAgents is more agents than one write can record changes for.
const manyAgents = store.MaxWriteChanges + 44

// sweepFixture is the agents part with one connected machine on either database.
type sweepFixture struct {
	*leadRecordsFixture
	t        *testing.T
	sqlite   bool
	machine  string
	commands *actionCommandsDouble
}

func onBothDatabases(t *testing.T, test func(*sweepFixture)) {
	t.Helper()
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			var db *store.Store
			if engine == "SQLite" {
				var err error
				if db, err = store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "sweep.sqlite")); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(db.Close)
			} else {
				db = openRecordsStore(t, storetest.NewDatabase(t, "agents_sweep"))
			}
			if err := db.Migrate(t.Context(), append(workersParts(), settings.Migrations(), chats.Migrations(), board.Migrations(), terminals.Migrations())...); err != nil {
				t.Fatal(err)
			}
			f := &sweepFixture{leadRecordsFixture: &leadRecordsFixture{db: db, registry: machines.NewRegistry()}, t: t, sqlite: engine == "SQLite"}
			f.commands = &actionCommandsDouble{State: link.NewState(db, f.registry, link.NewHub()), streams: map[string]string{}, held: map[string]bool{}}
			f.service = NewService(db, nil, f.registry, resumeCommandFixture{f.commands}, projects.NewService(db, nil, f.registry, nil, nil, t.Context()), nil, t.Context())
			f.service.Closings = &settings.Closings{}
			f.machine = f.leadRecordsFixture.machine(t)
			f.commands.streams[f.machine], f.commands.held[f.machine] = recordsID(t), true
			test(f)
		})
	}
}

func (f *sweepFixture) apply(do func(context.Context, *store.Tx) error) {
	f.t.Helper()
	var cause error
	if err := f.db.Write(f.t.Context(), func(ctx context.Context, tx *store.Tx) error { cause = do(ctx, tx); return cause }); err != nil {
		f.t.Fatalf("%v %#v", err, cause)
	}
}

func (f *sweepFixture) exec(query string, args ...any) {
	f.t.Helper()
	f.apply(func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, query, args...); return err })
}

func (f *sweepFixture) requireCount(want int, query string, args ...any) {
	f.t.Helper()
	var got int
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, query, args...).Scan(&got)
	}); err != nil {
		f.t.Fatal(err)
	}
	if got != want {
		f.t.Fatalf("%d rows, want %d: %s", got, want, query)
	}
}

func (f *sweepFixture) sweep() {
	f.t.Helper()
	if err := f.service.Sweep(f.t.Context(), time.Now()); err != nil {
		f.t.Fatal(err)
	}
}

func (f *sweepFixture) agents(count int, machine, state string) []string {
	f.t.Helper()
	// Bound each write even when several SQLite fixtures are running under the race detector.
	ids := make([]string, 0, count)
	for len(ids) < count {
		ids = append(ids, f.seedCountLeads(f.t, machine, state, true, min(16, count-len(ids)))...)
	}
	return ids
}

// fault lets each write of the kind fail that matches the condition. The returned function ends it.
func (f *sweepFixture) fault(event, table, condition string) func() {
	f.t.Helper()
	if f.sqlite {
		f.exec("CREATE TRIGGER fault BEFORE " + event + " ON " + table + " WHEN " + condition + " BEGIN SELECT RAISE(ABORT, 'fault'); END")
		return func() { f.t.Helper(); f.exec("DROP TRIGGER fault") }
	}
	f.exec("CREATE FUNCTION fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fault'; END $$")
	f.exec("CREATE TRIGGER fault BEFORE " + event + " ON " + table + " FOR EACH ROW WHEN (" + condition + ") EXECUTE FUNCTION fault()")
	return func() { f.t.Helper(); f.exec("DROP TRIGGER fault ON " + table) }
}

const heardOfPlace = "SELECT count(*) FROM thread_items WHERE agent_id=$1 AND (text LIKE '%has a free place for an agent.' OR text LIKE '%was removed, so %')"

// A lead that cannot be told of a place keeps its wait. The other leads that wait for the same
// machine hear at once, and nobody hears twice.
func TestOneLeadDoesNotSilenceTheOthers(t *testing.T) {
	t.Parallel()
	for name, removed := range map[string]bool{"a free place": false, "a removed machine": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			onBothDatabases(t, func(f *sweepFixture) {
				other := f.leadRecordsFixture.machine(f.t)
				leads := f.agents(3, f.machine, "idle")
				for _, lead := range leads {
					f.apply(func(ctx context.Context, tx *store.Tx) error {
						return f.service.Closings.AwaitPlace(ctx, tx, other, "", lead)
					})
				}
				broken := leads[0]
				end := f.fault("INSERT", "agent_waiting_notices", "NEW.lead_id = '"+broken+"'")
				if removed {
					f.apply(func(ctx context.Context, tx *store.Tx) error {
						if err := f.registry.Delete(ctx, tx, other); err != nil {
							return err
						}
						return f.service.RemoveMachine(ctx, tx, other)
					})
				}
				heard := func(want int) {
					f.t.Helper()
					f.requireCount(want, heardOfPlace, broken)
					f.requireCount(1-want, "SELECT count(*) FROM session_closing_waits")
					for _, lead := range leads[1:] {
						f.requireCount(1, heardOfPlace, lead)
					}
				}
				for range 2 {
					f.sweep()
					heard(0)
				}
				end()
				for range 2 {
					f.sweep()
					heard(1)
				}
			})
		})
	}
}

// Every lead hears in one sweep, also when more leads wait for one machine than one write can tell.
func TestManyLeadsHearOfAPlace(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(f *sweepFixture) {
		leads := f.agents(manyAgents, f.machine, "idle")
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			for _, lead := range leads {
				if err := f.service.Closings.AwaitPlace(ctx, tx, f.machine, "", lead); err != nil {
					return err
				}
			}
			return nil
		})
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			return f.registry.ApplyFacts(ctx, tx, f.machine, &linkv1.Facts{Os: "Linux", AgentLimit: manyAgents + 1})
		})
		for range 2 {
			f.sweep()
			f.requireCount(0, "SELECT count(*) FROM session_closing_waits")
			f.requireCount(manyAgents, "SELECT count(*) FROM thread_items WHERE text LIKE '%has a free place for an agent.'")
		}
	})
}

// A dialog that cannot be changed leaves the dialogs of the other agents alone, in one sweep and in
// whatever number.
func TestOneDialogDoesNotHoldTheOthers(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ connected, shown bool }{
		"a machine that is away": {},
		"a machine that is here": {connected: true, shown: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			onBothDatabases(t, func(f *sweepFixture) {
				broken := f.agents(manyAgents, f.machine, "working")[0]
				f.exec("UPDATE agents SET terminal_state=5, terminal_dialog_text='Continue?', terminal_waiting_since=$1, terminal_dialog_shown=$2", time.Now().Add(-time.Hour), !c.shown)
				if c.connected {
					f.exec("INSERT INTO link_connections(machine_id,stream_id,generation,connected_at,last_heard_at,agent_starts_received) VALUES($1,$2,1,clock_timestamp(),clock_timestamp(),true)", f.machine, f.commands.streams[f.machine])
				}
				end := f.fault("UPDATE", "agents", "OLD.id = '"+broken+"' AND NEW.terminal_dialog_shown <> OLD.terminal_dialog_shown")
				left := func(want int) {
					f.t.Helper()
					f.requireCount(want, "SELECT count(*) FROM agents WHERE terminal_dialog_shown <> $1", c.shown)
					f.requireCount(manyAgents-want, "SELECT count(DISTINCT key) FROM feed WHERE topic='agents' AND key IN (SELECT id FROM agents WHERE terminal_dialog_shown = $1)", c.shown)
				}
				for range 2 {
					f.sweep()
					left(1)
				}
				end()
				for range 2 {
					f.sweep()
					left(0)
				}
			})
		})
	}
}

// The end of a machine's stream hides every dialog in the same write, before any sweep. One agent
// that cannot be changed keeps its dialog until a sweep hides it.
func TestDisconnectHidesEveryDialog(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(f *sweepFixture) {
		ids := f.agents(manyAgents, f.machine, "working")
		broken := ids[0]
		f.exec("UPDATE agents SET terminal_state=5, terminal_dialog_text='Continue?', terminal_waiting_since=$1, terminal_dialog_shown=true", time.Now().Add(-time.Hour))
		// shown compares the reader of the leads with the records of the website.
		shown := func(want ...string) {
			f.t.Helper()
			if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				waits, err := f.service.waitsOf(ctx, tx, nil, ids)
				if err != nil {
					return err
				}
				agents, err := agentCollectionSource("agents", agentCollectionSelect+" ORDER BY a.id", "", scanAgentCollectionRecord, nil).Snapshot(ctx, tx)
				if err != nil {
					return err
				}
				var records []string
				for _, agent := range agents {
					if agent.GetTerminalDialog() != "" {
						records = append(records, agent.GetId())
					}
				}
				if got := slices.Sorted(maps.Keys(waits)); !slices.Equal(got, want) || !slices.Equal(records, want) {
					f.t.Fatalf("%d waits and %d records show a dialog, want %v.", len(got), len(records), want)
				}
				return nil
			}); err != nil {
				f.t.Fatal(err)
			}
		}
		end := f.fault("UPDATE", "agents", "OLD.id = '"+broken+"' AND NEW.terminal_dialog_shown <> OLD.terminal_dialog_shown")
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			return f.service.TerminalStreamClosed(ctx, tx, f.machine)
		})
		shown(broken)
		f.requireCount(1, "SELECT count(*) FROM feed WHERE topic='agents'")
		f.requireCount(1, "SELECT count(*) FROM feed WHERE topic='agents' AND key=$1", leadRefreshKey)
		end()
		f.sweep()
		shown()
	})
}

// A delivered notice that cannot leave the queue is undone and holds back only the later notices of its
// own lead. Every lead keeps the order of its notices, and nobody hears one twice.
func TestOneNoticeDoesNotHoldTheOthers(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(f *sweepFixture) {
		leads := f.agents(3, f.machine, "idle")
		texts := []string{"First.", "Second.", "Third.", "Fourth."}
		for _, text := range texts {
			for _, lead := range leads {
				f.exec("INSERT INTO agent_waiting_notices(machine_id,lead_id,origin,text) VALUES($1,$2,'lgtm_studio',$3)", f.machine, lead, text)
			}
		}
		heard := func(lead string, want []string) {
			f.t.Helper()
			var got []string
			if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				rows, err := tx.Query(ctx, "SELECT text FROM thread_items WHERE agent_id=$1 AND text=ANY($2) ORDER BY number", lead, texts)
				if err != nil {
					return err
				}
				got, err = pgx.CollectRows(rows, pgx.RowTo[string])
				return err
			}); err != nil {
				f.t.Fatal(err)
			}
			if !slices.Equal(got, want) {
				f.t.Fatalf("The lead heard %q, want %q.", got, want)
			}
		}
		end := f.fault("DELETE", "agent_waiting_notices", "OLD.lead_id = '"+leads[0]+"' AND OLD.text = 'Third.'")
		for range 2 {
			f.sweep()
			heard(leads[0], texts[:2])
			f.requireCount(2, "SELECT count(*) FROM agent_waiting_notices")
			for _, lead := range leads[1:] {
				heard(lead, texts)
			}
		}
		end()
		for range 2 {
			f.sweep()
			f.requireCount(0, "SELECT count(*) FROM agent_waiting_notices")
			for _, lead := range leads {
				heard(lead, texts)
			}
		}
	})
}

// One sweep handles every agent of a machine that has more of them than one write can change.
func TestSweepOfManyAgents(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]func(*sweepFixture){
		"starts past their deadline": func(f *sweepFixture) {
			f.agents(manyAgents, f.machine, "starting")
			f.exec("UPDATE agents SET created_at=$1", time.Now().Add(-time.Hour))
			f.sweep()
			f.requireCount(manyAgents, "SELECT count(*) FROM agents WHERE state='failed' AND failure_reason='start_timed_out'")
			f.requireCount(manyAgents, "SELECT count(*) FROM link_commands WHERE action='stop_agent'")
		},
		"notices": func(f *sweepFixture) {
			for _, lead := range f.agents(manyAgents, f.machine, "idle") {
				f.exec("INSERT INTO agent_waiting_notices(machine_id,lead_id,origin,text) VALUES($1,$2,'lgtm_studio','A place is free.')", f.machine, lead)
			}
			f.sweep()
			f.requireCount(0, "SELECT count(*) FROM agent_waiting_notices")
			f.requireCount(manyAgents, "SELECT count(*) FROM thread_items WHERE text='A place is free.'")
		},
		"an idle team": func(f *sweepFixture) {
			members, lead := f.agents(manyAgents, f.machine, "idle"), f.agents(1, f.machine, "stopped")[0]
			f.exec("UPDATE agents SET started_by_agent_id=$1, name=id, role='builder', task='Work', created_at=$2, started_at=$2 WHERE id<>$1 AND state='idle'", members[0], time.Now().Add(-2*time.Hour))
			f.exec("UPDATE agents SET started_by_agent_id=$2, role='team_lead', task='Lead', created_at=$3, started_at=$3 WHERE id=$1", members[0], lead, time.Now().Add(-2*time.Hour))
			f.exec("UPDATE thread_items SET began_at=$1", time.Now().Add(-2*time.Hour))
			f.exec("INSERT INTO teams(id,project_id,number,name,sprint_ids) VALUES($1,'project',1,'Team 1',$2)", members[0], []string{})
			now := time.Now()
			for range 2 {
				if err := f.service.sweepMachine(f.t.Context(), f.machine, &now, stallRules{on: true, teamIdle: time.Hour}); err != nil {
					f.t.Fatal(err)
				}
				f.requireCount(1, "SELECT count(*) FROM team_idle_closes")
				f.requireCount(manyAgents, "SELECT count(*) FROM link_commands WHERE action='stop_agent'")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			onBothDatabases(t, test)
		})
	}
}

// The removal of a machine ends every terminal, also when more agents have one than one write can
// name.
func TestRemovalOfManyTerminals(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(f *sweepFixture) {
		f.agents(manyAgents, f.machine, "working")
		f.exec("UPDATE agents SET terminal_id='terminal-' || id WHERE machine_id=$1", f.machine)
		f.exec(`INSERT INTO terminals(id,name,place_kind,place_id,checkout_kind,checkout_id,machine_id,folder_label,state,opened_at,agent_id,owner_revision)
SELECT terminal_id,'Builder','project',project_id,'agent',id,machine_id,name,'open',clock_timestamp(),id,1 FROM agents WHERE machine_id=$1`, f.machine)
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			if err := f.registry.Delete(ctx, tx, f.machine); err != nil {
				return err
			}
			return f.service.RemoveMachine(ctx, tx, f.machine)
		})
		f.requireCount(manyAgents, "SELECT count(*) FROM terminals WHERE state='ended' AND owner_revision<0")
		f.requireCount(1, "SELECT count(*) FROM feed WHERE topic='terminals'")
	})
}
