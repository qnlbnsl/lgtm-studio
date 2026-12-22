package maps

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

const (
	desk = "0190a000-0000-7000-8000-0000000000aa"
	lead = "0190a000-0000-7000-8000-000000000001"
)

// fakeMachine holds the files of one checkout as its machine would answer them.
type fakeMachine struct {
	mu           sync.Mutex
	checkoutPath string
	online       bool
	// kind is the entry kind of floorplan/index.html, or unspecified when it is missing.
	kind     linkv1.EntryKind
	page     []byte
	counts   *linkv1.MapCounts
	messages []string
	busy     bool
}

func (f *fakeMachine) Call(_ context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if machineID != desk || req.Call.GetCheckoutPath() != f.checkoutPath {
		return machinecalls.Result{}, errors.New("The fixture does not have this checkout.")
	}
	reply := func(r *linkv1.CallReply) (machinecalls.Result, error) { return machinecalls.Result{Reply: r}, nil }
	switch kind := req.Call.GetKind().(type) {
	case *linkv1.MachineCall_StatMap:
		if f.kind == linkv1.EntryKind_ENTRY_KIND_UNSPECIFIED {
			return reply(&linkv1.CallReply{Result: &linkv1.CallReply_StatMap{StatMap: &linkv1.MapStat{}}})
		}
		return reply(&linkv1.CallReply{Result: &linkv1.CallReply_StatMap{StatMap: &linkv1.MapStat{
			Exists: true, Size: uint64(len(f.page)), ModifiedAt: timestamppb.New(time.Unix(1_800_000_000, 0)), Counts: f.counts,
		}}})
	case *linkv1.MachineCall_ListFolder:
		if kind.ListFolder.GetPath() != "floorplan" {
			return machinecalls.Result{}, errors.New("The fixture lists only the floorplan folder.")
		}
		entries := []*linkv1.FolderEntry{{Name: "graph.json", Kind: linkv1.EntryKind_ENTRY_KIND_FILE, Size: 10}}
		if f.kind != linkv1.EntryKind_ENTRY_KIND_UNSPECIFIED {
			entries = append(entries, &linkv1.FolderEntry{Name: "index.html", Kind: f.kind, Size: uint64(len(f.page))})
		}
		return reply(&linkv1.CallReply{Result: &linkv1.CallReply_ListFolder{ListFolder: &linkv1.ListFolderReply{Entries: entries}}})
	case *linkv1.MachineCall_ReadFile:
		if kind.ReadFile.GetPath() != "floorplan/index.html" {
			return machinecalls.Result{}, errors.New("The fixture reads only the map's page.")
		}
		start := min(int(kind.ReadFile.GetOffset()), len(f.page))
		end := min(start+int(kind.ReadFile.GetLength()), len(f.page))
		return machinecalls.Result{
			Reply: &linkv1.CallReply{Result: &linkv1.CallReply_ReadFile{ReadFile: &linkv1.FileInfo{
				Size: uint64(len(f.page)), Kind: linkv1.FileKind_FILE_KIND_TEXT,
			}}},
			Data: append([]byte(nil), f.page[start:end]...),
		}, nil
	}
	return machinecalls.Result{}, errors.New("The fixture has no answer for this call.")
}

type fakeCheckouts map[string]*fakeMachine

func (f fakeCheckouts) Call(ctx context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error) {
	checkout := f[req.Call.GetCheckoutPath()]
	if checkout == nil {
		return machinecalls.Result{}, errors.New("The fixture does not have this checkout.")
	}
	return checkout.Call(ctx, machineID, req)
}

type fixture struct {
	t       *testing.T
	db      *store.Store
	machine *fakeMachine
	service *Service
	display *display.Listener
}

var errBusy = errors.New("The agent is starting.")

func newFixture(t *testing.T) *fixture {
	db := migrated.NewStore(t, "maps")
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
CREATE TABLE repositories (id text PRIMARY KEY);
CREATE TABLE repository_folders (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL,
    resolved_path text NOT NULL);
CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, folder_id text NOT NULL,
    lead_agent_id text NOT NULL, kind text, archived boolean NOT NULL DEFAULT false);
CREATE TABLE agents (id text PRIMARY KEY, machine_id text NOT NULL, checkout_folder_id text,
    branch text, worktree_path text, active_turn bigint);
INSERT INTO repositories VALUES ('r1');
INSERT INTO repository_folders VALUES ('f1', 'r1', '`+desk+`', '/work/shop');
INSERT INTO projects VALUES ('p1', 'r1', 'f1', '`+lead+`', 'work');
INSERT INTO agents VALUES ('`+lead+`', '`+desk+`', NULL, 'work-branch', '/work/trees/lead', NULL)`)
		return err
	}); err != nil {
		t.Fatalf("The stand-in tables could not be made: %v", err)
	}
	machine := &fakeMachine{checkoutPath: "/work/trees/lead", online: true}
	listener := display.New(display.Options{Ports: []int{0}, BindHost: "127.0.0.1"})
	t.Cleanup(listener.Close)
	f := &fixture{t: t, db: db, machine: machine, display: listener}
	f.service = New(Options{
		Store: db, Display: listener, Poll: time.Hour,
		Held: func(context.Context, *store.Tx, string) (bool, error) {
			machine.mu.Lock()
			defer machine.mu.Unlock()
			return machine.online, nil
		},
		Deliver: func(ctx context.Context, tx *store.Tx, machineID, agentID, text string) (uint64, error) {
			machine.mu.Lock()
			defer machine.mu.Unlock()
			if machine.busy {
				return 0, errBusy
			}
			machine.messages = append(machine.messages, agentID+": "+text)
			// The idle lead begins turn 7 with the message.
			_, err := tx.Exec(ctx, `UPDATE agents SET active_turn = 7 WHERE id = $1`, agentID)
			return 7, err
		},
		CannotReceive: func(err error) bool { return errors.Is(err, errBusy) },
	})
	f.service.SetMachines(machine)
	return f
}

func (f *fixture) exec(sql string) {
	f.t.Helper()
	if err := f.db.Write(f.t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, sql)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
}

func wantCode(t *testing.T, err error, code connect.Code, sentence string) {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != code || (sentence != "" && ce.Message() != sentence) {
		t.Fatalf("The call ended with %v, want %v with %q.", err, code, sentence)
	}
}

// "Draw" sends the lead the message from LGTM Studio, and the watched map shows "being built" until
// the turn of that message ends. Then the map shows with its facts.
func TestBuildShowsBuildingUntilTheTurnEnds(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sent := make(chan *lgtmv1.CodebaseMap, 8)
	done := make(chan error, 1)
	go func() {
		done <- f.service.follow(ctx, target{projectID: "p1"}, func(context.Context) error { return nil },
			func(_ context.Context, m *lgtmv1.CodebaseMap) error { sent <- m; return nil })
	}()
	next := func(what string) *lgtmv1.CodebaseMap {
		t.Helper()
		select {
		case m := <-sent:
			return m
		case err := <-done:
			t.Fatalf("The watch ended with %v before %s.", err, what)
		case <-time.After(10 * time.Second):
			t.Fatalf("The watch sent nothing for %s.", what)
		}
		return nil
	}
	if m := next("the first state"); m.GetState() != lgtmv1.MapState_MAP_STATE_NONE || m.GetBuilding() || m.GetProjectId() != "p1" {
		t.Fatalf("A project without a map shows %v.", m)
	}

	if _, err := f.service.BuildMap(t.Context(), connect.NewRequest(&lgtmv1.BuildMapRequest{ProjectId: "p1"})); err != nil {
		t.Fatal(err)
	}
	if len(f.machine.messages) != 1 || f.machine.messages[0] != lead+": "+BuildMessage {
		t.Fatalf("The lead received %v.", f.machine.messages)
	}
	if m := next("the build"); !m.GetBuilding() || m.GetState() != lgtmv1.MapState_MAP_STATE_NONE {
		t.Fatalf("A map that is being built shows %v.", m)
	}

	// The agent writes the map and ends its turn.
	f.machine.mu.Lock()
	f.machine.kind = linkv1.EntryKind_ENTRY_KIND_FILE
	f.machine.page = []byte("<html>map</html>")
	files, lines := uint32(42), uint32(1200)
	f.machine.counts = &linkv1.MapCounts{GeneratedAt: timestamppb.New(time.Unix(1_800_000_100, 0)), Files: &files, Lines: &lines}
	f.machine.mu.Unlock()
	f.exec(`UPDATE agents SET active_turn = NULL`)
	if err := f.service.turnEnded(t.Context(), nil, desk, &linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{AgentId: lead, Turn: 7}}}); err != nil {
		t.Fatal(err)
	}
	m := next("the end of the turn")
	want := &lgtmv1.MapFacts{GeneratedAt: timestamppb.New(time.Unix(1_800_000_100, 0)), Files: &files, Lines: &lines}
	if m.GetBuilding() || m.GetState() != lgtmv1.MapState_MAP_STATE_READY || m.GetSizeBytes() != 16 || !proto.Equal(m.GetFacts(), want) {
		t.Fatalf("The built map shows %v.", m)
	}

	f.machine.busy = true
	_, err := f.service.BuildMap(t.Context(), connect.NewRequest(&lgtmv1.BuildMapRequest{ProjectId: "p1"}))
	wantCode(t, err, connect.CodeFailedPrecondition, "The agent cannot receive a message now.")
	f.machine.online = false
	_, err = f.service.BuildMap(t.Context(), connect.NewRequest(&lgtmv1.BuildMapRequest{ProjectId: "p1"}))
	wantCode(t, err, connect.CodeUnavailable, "The machine is not connected.")
	_, err = f.service.BuildMap(t.Context(), connect.NewRequest(&lgtmv1.BuildMapRequest{RepositoryId: "r1"}))
	wantCode(t, err, connect.CodeFailedPrecondition, "No agent can build this map.")
	cancel()
	<-done
}

func TestRepositoryMapUsesTheBuildersAttachment(t *testing.T) {
	t.Parallel()
	const repoAgent = "0190a000-0000-7000-8000-000000000002"
	f := newFixture(t)
	f.exec(`INSERT INTO repository_folders VALUES ('f2', 'r1', '` + desk + `', '/work/shop-agent');
INSERT INTO projects VALUES ('p2', 'r1', 'f2', '` + repoAgent + `', 'repository');
INSERT INTO agents VALUES ('` + repoAgent + `', '` + desk + `', NULL, NULL, NULL, NULL)`)
	first := &fakeMachine{checkoutPath: "/work/shop", kind: linkv1.EntryKind_ENTRY_KIND_FILE, page: []byte("<html>first map</html>")}
	builder := &fakeMachine{checkoutPath: "/work/shop-agent", kind: linkv1.EntryKind_ENTRY_KIND_FILE, page: []byte("<html>repository agent map</html>")}
	f.service.SetMachines(fakeCheckouts{first.checkoutPath: first, builder.checkoutPath: builder})
	ctx := t.Context()

	f.exec(`UPDATE agents SET active_turn = 3 WHERE id = '` + repoAgent + `'`)
	_, busyErr := f.service.BuildMap(ctx, connect.NewRequest(&lgtmv1.BuildMapRequest{RepositoryId: "r1"}))
	wantCode(t, busyErr, connect.CodeFailedPrecondition, "Wait for the current turn to finish before drawing the architecture.")
	if len(f.machine.messages) != 0 {
		t.Fatal("Drawing the architecture interrupted repository setup.")
	}
	f.exec(`UPDATE agents SET active_turn = NULL WHERE id = '` + repoAgent + `'`)
	if _, err := f.service.BuildMap(ctx, connect.NewRequest(&lgtmv1.BuildMapRequest{RepositoryId: "r1"})); err != nil {
		t.Fatal(err)
	}
	if len(f.machine.messages) != 1 || f.machine.messages[0] != repoAgent+": "+BuildMessage {
		t.Fatalf("The repository agent received %v.", f.machine.messages)
	}
	stop := errors.New("The watch sent its first state.")
	var watched *lgtmv1.CodebaseMap
	err := f.service.follow(ctx, target{repositoryID: "r1"}, func(context.Context) error { return nil },
		func(_ context.Context, m *lgtmv1.CodebaseMap) error {
			watched = m
			return stop
		})
	if !errors.Is(err, stop) {
		t.Fatalf("The watch ended with %v.", err)
	}
	if watched.GetState() != lgtmv1.MapState_MAP_STATE_READY || !watched.GetBuilding() || watched.GetSizeBytes() != uint64(len(builder.page)) {
		t.Errorf("The watch did not describe the repository agent's map: %v.", watched)
	}

	opened, err := f.service.OpenMap(ctx, connect.NewRequest(&lgtmv1.OpenMapRequest{RepositoryId: "r1"}))
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, opened.Msg.GetFrame().GetUrl(), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || string(body) != string(builder.page) {
		t.Fatalf("The frame answered %d with %q, want the repository agent's map.", res.StatusCode, body)
	}
}

func TestProjectMapMatchesTheLeadsCheckout(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.exec(`INSERT INTO repository_folders VALUES ('f2', 'r1', '` + desk + `', '/work/other-shop');
INSERT INTO repository_folders VALUES ('f3', 'r1', 'other-machine', '/work/remote-shop');
INSERT INTO repositories VALUES ('r2');
INSERT INTO repository_folders VALUES ('f4', 'r2', '` + desk + `', '/work/unrelated-shop')`)
	project := target{projectID: "p1"}
	check := func(wantPath string, wantErr error) {
		t.Helper()
		resolved, err := f.service.readPlace(t.Context(), project)
		if !errors.Is(err, wantErr) || err == nil && (resolved.path != wantPath || resolved.machineID != desk || resolved.agentID != lead) {
			t.Fatalf("The project resolved to %+v with %v, want %q with %v.", resolved, err, wantPath, wantErr)
		}
	}
	check("/work/trees/lead", nil)
	f.exec(`UPDATE agents SET worktree_path = NULL`)
	check("", errNoCheckout)
	f.exec(`UPDATE projects SET kind = NULL; UPDATE agents SET branch = NULL`)
	check("/work/shop", nil)
	f.exec(`UPDATE agents SET checkout_folder_id = 'f2'`)
	check("/work/other-shop", nil)
	f.exec(`UPDATE agents SET checkout_folder_id = 'f3'`)
	check("", errNoCheckout)
	f.exec(`UPDATE agents SET checkout_folder_id = 'f4'`)
	check("", errNoCheckout)
}

// The frame serves only floorplan/index.html, with a policy that blocks background requests. A
// page that is a symbolic link or missing is refused.
func TestOpenMapServesOnlyThePage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	open := func() (*lgtmv1.MapFrame, error) {
		res, err := f.service.OpenMap(t.Context(), connect.NewRequest(&lgtmv1.OpenMapRequest{ProjectId: "p1"}))
		if err != nil {
			return nil, err
		}
		return res.Msg.GetFrame(), nil
	}
	_, err := open()
	wantCode(t, err, connect.CodeFailedPrecondition, "The map has not been built.")
	f.machine.kind = linkv1.EntryKind_ENTRY_KIND_LINK
	f.machine.page = []byte("<html>elsewhere</html>")
	_, err = open()
	wantCode(t, err, connect.CodeFailedPrecondition, "The map's page is not a regular file.")

	f.machine.kind = linkv1.EntryKind_ENTRY_KIND_FILE
	f.machine.page = []byte("<html>" + strings.Repeat("m", 1<<20) + "</html>")
	frame, err := open()
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Get(frame.GetUrl())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	policy := res.Header.Get("Content-Security-Policy")
	if res.StatusCode != http.StatusOK || string(body) != string(f.machine.page) ||
		!strings.Contains(policy, "connect-src 'none'") || !strings.Contains(policy, "form-action 'none'") {
		t.Fatalf("The frame answered %d with %d bytes and the policy %q.", res.StatusCode, len(body), policy)
	}
	var cookie *http.Cookie
	for _, c := range res.Cookies() {
		if strings.HasPrefix(c.Name, "lgtm_frame_") {
			cookie = c
		}
	}
	address, _ := url.Parse(frame.GetUrl())
	req, _ := http.NewRequest(http.MethodGet, "http://"+address.Host+"/graph.json", nil)
	req.AddCookie(cookie)
	other, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	other.Body.Close()
	if other.StatusCode != http.StatusNotFound {
		t.Fatalf("Another file of the checkout answered %d.", other.StatusCode)
	}

	if _, err := f.service.ReleaseMap(t.Context(), connect.NewRequest(&lgtmv1.ReleaseMapRequest{Id: frame.GetId()})); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.display.Owner(frame.GetId()); ok {
		t.Fatal("The released frame is open.")
	}
}
