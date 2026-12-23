package linktest

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	bolt "go.etcd.io/bbolt"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// Stack item 1 proves the joint cutover. The private launcher
// deploy/test/checks-s5.sh runs TestSprintFiveCutoverAdmission against its
// owned stack and keeps the emitted record. The paired suite runs the same
// steps against a fixture server with PostgreSQL.

const (
	cutoverShapeFile      = "testdata/s5-cutover-receipt.json"
	cutoverOriginVariable = "LGTM_S5_ORIGIN"
	cutoverCommitVariable = "LGTM_S5_CANDIDATE_COMMIT"
	cutoverPassword       = "LGTM_WEB_PASSWORD"
	cutoverRefusalReason  = "link_revision_mismatch"
)

var cutoverRefusalMessage = fmt.Sprintf("The server speaks revision %d of the link.", linkRevision)

// cutoverRecord is the record that the launcher validates and keeps. Its
// shape is the shared file in testdata, which the launcher assertions read too.
type cutoverRecord struct {
	CandidateCommit string `json:"candidate_commit"`
	LinkRevision    uint32 `json:"link_revision"`
	Refusal         struct {
		Code    string `json:"code"`
		Reason  string `json:"reason"`
		Message string `json:"message"`
	} `json:"refusal"`
	Welcome struct {
		LinkRevision    uint32 `json:"link_revision"`
		LastEventNumber uint64 `json:"last_event_number"`
	} `json:"welcome"`
	RetainedCutoff    uint64 `json:"retained_cutoff"`
	FreshReportNumber uint64 `json:"fresh_report_number"`
}

type cutoverShape struct {
	Test         string              `json:"test"`
	OutputPrefix string              `json:"output_prefix"`
	Fields       map[string]any      `json:"fields"`
	Fixed        map[string]any      `json:"fixed"`
	Above        map[string][]string `json:"above"`
	Example      json.RawMessage     `json:"example"`
	Refusals     map[string]string   `json:"refusals"`
}

func readCutoverShape(t *testing.T) cutoverShape {
	t.Helper()
	body, err := os.ReadFile(filepath.FromSlash(cutoverShapeFile))
	var shape cutoverShape
	if err != nil || json.Unmarshal(body, &shape) != nil || shape.Test == "" || shape.OutputPrefix == "" ||
		len(shape.Fields) == 0 || len(shape.Example) == 0 {
		t.Fatal("Could not read the shared shape of the cutover record.")
	}
	// Validate the launcher's offline example against its own snapshot first.
	// Only the expectations and the example are rebound to the live contract.
	if err := checkCutoverRecord(shape, shape.Example); err != nil {
		t.Fatalf("The launcher's cutover example does not fit its shape: %v.", err)
	}
	var example map[string]any
	if json.Unmarshal(shape.Example, &example) != nil {
		t.Fatal("Could not read the cutover example.")
	}
	for _, fields := range []map[string]any{shape.Fixed, example} {
		welcome, okWelcome := fields["welcome"].(map[string]any)
		refusal, okRefusal := fields["refusal"].(map[string]any)
		if !okWelcome || !okRefusal {
			t.Fatal("The cutover shape lacks a Welcome or a refusal.")
		}
		fields["link_revision"] = float64(linkRevision)
		welcome["link_revision"] = float64(linkRevision)
		refusal["message"] = cutoverRefusalMessage
	}
	shape.Example, err = json.Marshal(example)
	if err != nil {
		t.Fatal("Could not encode the current cutover example.")
	}
	return shape
}

var cutoverCommitPattern = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// checkCutoverRecord names the first field path that breaks the shape. The
// error never holds a field value, because the record leaves the test.
func checkCutoverRecord(shape cutoverShape, body []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var record map[string]any
	if decoder.Decode(&record) != nil || decoder.More() {
		return errors.New("the record is not one JSON object")
	}
	if err := checkCutoverFields("", shape.Fields, record); err != nil {
		return err
	}
	if err := checkCutoverFixed("", shape.Fixed, record); err != nil {
		return err
	}
	for field, below := range shape.Above {
		number, _ := cutoverLookup(record, field).(json.Number)
		above, _ := number.Int64()
		for _, other := range below {
			value, _ := cutoverLookup(record, other).(json.Number)
			lower, _ := value.Int64()
			if above <= lower {
				return fmt.Errorf("the field %s is not above %s", field, other)
			}
		}
	}
	return nil
}

func checkCutoverFields(path string, fields map[string]any, record map[string]any) error {
	for name := range record {
		if _, ok := fields[name]; !ok {
			return fmt.Errorf("the record has the unexpected field %s%s", path, name)
		}
	}
	for name, kind := range fields {
		value, ok := record[name]
		if !ok {
			return fmt.Errorf("the record lacks the field %s%s", path, name)
		}
		switch kind := kind.(type) {
		case map[string]any:
			nested, ok := value.(map[string]any)
			if !ok {
				return fmt.Errorf("the field %s%s is not an object", path, name)
			}
			if err := checkCutoverFields(path+name+".", kind, nested); err != nil {
				return err
			}
		case string:
			if !cutoverValueHasType(kind, value) {
				return fmt.Errorf("the field %s%s is not of type %s", path, name, kind)
			}
		default:
			return fmt.Errorf("the shape of the field %s%s is unknown", path, name)
		}
	}
	return nil
}

func cutoverValueHasType(kind string, value any) bool {
	switch kind {
	case "commit":
		text, ok := value.(string)
		return ok && cutoverCommitPattern.MatchString(text)
	case "count":
		number, ok := value.(json.Number)
		if !ok || strings.ContainsAny(number.String(), ".eE") {
			return false
		}
		parsed, err := number.Int64()
		return err == nil && parsed >= 0
	case "text":
		text, ok := value.(string)
		return ok && text != ""
	}
	return false
}

func checkCutoverFixed(path string, fixed map[string]any, record map[string]any) error {
	for name, want := range fixed {
		switch want := want.(type) {
		case map[string]any:
			nested, _ := record[name].(map[string]any)
			if err := checkCutoverFixed(path+name+".", want, nested); err != nil {
				return err
			}
		case float64:
			number, ok := record[name].(json.Number)
			if got, err := number.Int64(); !ok || err != nil || float64(got) != want {
				return fmt.Errorf("the field %s%s does not hold its fixed number", path, name)
			}
		default:
			if record[name] != want {
				return fmt.Errorf("the field %s%s does not hold its fixed value", path, name)
			}
		}
	}
	return nil
}

func cutoverLookup(record map[string]any, path string) any {
	var value any = record
	for _, part := range strings.Split(path, ".") {
		object, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		value = object[part]
	}
	return value
}

// TestSprintFiveCutoverShape freezes the reader of the shared shape. It runs
// today and is a control: the example fits, and each broken variant names the
// broken field without its value.
func TestSprintFiveCutoverShape(t *testing.T) {
	t.Parallel()
	shape := readCutoverShape(t)
	if err := checkCutoverRecord(shape, shape.Example); err != nil {
		t.Fatalf("The example of the shared shape does not fit the shape: %v.", err)
	}
	if shape.Test != "TestSprintFiveCutoverAdmission" || shape.OutputPrefix != "S5_CUTOVER_RECEIPT " {
		t.Fatal("The shared shape names another test or output prefix than this file emits.")
	}
	const planted = "planted-cutover-value"
	for name, change := range map[string]func(map[string]any){
		"missing field":    func(r map[string]any) { delete(r, "retained_cutoff") },
		"extra field":      func(r map[string]any) { r["connection_token"] = planted },
		"nested extra":     func(r map[string]any) { r["welcome"].(map[string]any)["token"] = planted },
		"wrong commit":     func(r map[string]any) { r["candidate_commit"] = planted },
		"wrong revision":   func(r map[string]any) { r["link_revision"] = linkRevision - 1 },
		"wrong Welcome":    func(r map[string]any) { r["welcome"].(map[string]any)["link_revision"] = linkRevision - 1 },
		"wrong message":    func(r map[string]any) { r["refusal"].(map[string]any)["message"] = planted },
		"text count":       func(r map[string]any) { r["fresh_report_number"] = planted },
		"fraction":         func(r map[string]any) { r["fresh_report_number"] = 6.5 },
		"report at mark":   func(r map[string]any) { r["fresh_report_number"] = r["welcome"].(map[string]any)["last_event_number"] },
		"report at cutoff": func(r map[string]any) { r["fresh_report_number"] = r["retained_cutoff"] },
	} {
		var record map[string]any
		if json.Unmarshal(shape.Example, &record) != nil {
			t.Fatal("Could not copy the example of the shared shape.")
		}
		change(record)
		body, _ := json.Marshal(record)
		err := checkCutoverRecord(shape, body)
		if err == nil {
			t.Errorf("The shape reader accepted the record with a %s.", name)
		} else if strings.Contains(err.Error(), planted) {
			t.Errorf("The shape reader printed a field value for the record with a %s.", name)
		}
	}
}

// cutoverTarget is the server that the cutover test admits a machine to.
type cutoverTarget struct {
	page   lgtmv1connect.RunnerServiceClient
	link   linkv1connect.LinkServiceClient
	server *servertest.Server
	db     *pgx.Conn
}

// openCutoverTarget uses the launcher's owned stack when it names one, and a
// fixture server with PostgreSQL otherwise.
func openCutoverTarget(t *testing.T) cutoverTarget {
	t.Helper()
	origin := os.Getenv(cutoverOriginVariable)
	if origin == "" {
		requirePostgres(t)
		server := startPairedServer(t, servertest.Options{Password: fixturePassword})
		return cutoverTarget{page: server.Clients(t), link: server.Link(), server: server, db: openObserver(t, server)}
	}
	if !strings.HasPrefix(origin, "http://127.0.0.1:") {
		t.Fatal("The owned stack must be named by its loopback origin.")
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal("Could not create the cookie jar of the website runner.")
	}
	website := &http.Client{Jar: jar, Timeout: 15 * time.Second}
	session := lgtmv1connect.NewSessionServiceClient(website, origin)
	res, err := session.SignIn(t.Context(), connect.NewRequest(&webv1.SignInRequest{Password: os.Getenv(cutoverPassword)}))
	if err != nil || res.Msg.GetResult() != webv1.SignInResult_SIGN_IN_RESULT_SIGNED_IN {
		t.Fatal("Could not sign in to the website of the owned stack.")
	}
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	stream := &http.Client{Transport: &http.Transport{Protocols: &protocols, Proxy: nil}}
	return cutoverTarget{
		page: lgtmv1connect.NewRunnerServiceClient(website, origin),
		link: linkv1connect.NewLinkServiceClient(stream, origin),
	}
}

type linkRefusal struct {
	code, reason, message string
}

// signedOldRevisionExchange sends a valid Hello of an earlier revision with a
// signed Proof after it verified the Challenge, and returns the refusal.
func signedOldRevisionExchange(t *testing.T, link linkv1connect.LinkServiceClient, serverKey ed25519.PublicKey,
	opts runnertest.Options, id string, revision uint32, first uint64,
) linkRefusal {
	t.Helper()
	ctx, cancel := fixtureContext(t, 15*time.Second)
	defer cancel()
	stream := link.Open(ctx)
	defer stream.CloseRequest()
	defer stream.CloseResponse()
	hello := &linkv1.Hello{
		MachineId: id, LinkRevision: revision, RunId: newPairedID(), FirstEventNumber: first,
		AcknowledgedEventNumber: first - 1, LastEventNumber: first - 1,
	}
	challenge := scriptedChallenge(t, stream, serverKey, hello)
	if err := sendScriptedProof(stream, readMachineKey(t, opts), hello, challenge); err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("The revision %d peer could not send Proof (%s).", revision, connect.CodeOf(err))
	}
	frame, err := stream.Receive()
	if frame != nil {
		if frame.GetWelcome() != nil {
			t.Fatalf("The signed revision %d peer received a revision %d Welcome instead of a refusal.",
				revision, frame.GetWelcome().GetLinkRevision())
		}
		t.Fatalf("The signed revision %d peer received a frame instead of a refusal.", revision)
	}
	var coded *connect.Error
	refusal := linkRefusal{code: connect.CodeOf(err).String()}
	if errors.As(err, &coded) {
		refusal.message = coded.Message()
	}
	refusal.reason = strings.Join(stream.ResponseTrailer().Values("Lgtm-Link-Refusal"), ",")
	return refusal
}

func requireRevisionRefusal(t *testing.T, refusal linkRefusal, revision uint32) {
	t.Helper()
	if refusal.code != connect.CodeFailedPrecondition.String() || refusal.reason != cutoverRefusalReason {
		t.Fatalf("The signed revision %d peer ended with code %s and refusal %q, want failed_precondition and %s.",
			revision, refusal.code, refusal.reason, cutoverRefusalReason)
	}
	if refusal.message != cutoverRefusalMessage {
		t.Fatalf("The signed revision %d refusal did not say %q.", revision, cutoverRefusalMessage)
	}
}

// cutoverMark reads the committed mark, which is zero before the first report.
func cutoverMark(t *testing.T, db *pgx.Conn, id string) uint64 {
	t.Helper()
	return scalar[uint64](t, db, "SELECT coalesce((SELECT event_mark FROM link_machines WHERE machine_id=$1), 0)", id)
}

// readOutboxNumbers lists the numbers of the stopped runner's unacknowledged events.
func readOutboxNumbers(t *testing.T, opts runnertest.Options) []uint64 {
	t.Helper()
	db, err := bolt.Open(filepath.Join(opts.StateDir, "runner.db"), 0o600, &bolt.Options{ReadOnly: true, Timeout: time.Second})
	if err != nil {
		t.Fatal("Could not open the stopped runner's runner.db for inspection.")
	}
	defer db.Close()
	var numbers []uint64
	err = db.View(func(tx *bolt.Tx) error {
		bucket := tx.Bucket([]byte("events"))
		if bucket == nil {
			return errors.New("the events bucket is missing")
		}
		return bucket.ForEach(func(key, _ []byte) error {
			if len(key) != 8 {
				return errors.New("an event key is not a number")
			}
			numbers = append(numbers, binary.BigEndian.Uint64(key))
			return nil
		})
	})
	if err != nil {
		t.Fatal("Could not read the stopped runner's sequenced outbox.")
	}
	return numbers
}

// freshInventoryAbove waits for the AgentStarts report of an approved stream
// above a number. It requires Facts, HarnessesFound and an empty AgentStarts
// in that order directly above the number and returns the AgentStarts number.
func freshInventoryAbove(t *testing.T, leg *relayLeg, after uint64, stage string) uint64 {
	t.Helper()
	var inventory sprintFiveRelayReport
	waitFor(t, 20*time.Second, "the fresh AgentStarts inventory of the approved stream", func() bool {
		for _, report := range leg.observeSprintFive().reports {
			if report.kind == "agent_starts" && report.stage == stage && report.number > after {
				inventory = report
				return true
			}
		}
		return false
	})
	trace := leg.observe()
	var numbers []uint64
	var kinds []reportDelivery
	for i, number := range trace.events {
		if number > after {
			numbers = append(numbers, number)
			kinds = append(kinds, trace.reports[i])
		}
	}
	want := sequenceRange(after+1, after+3)
	if inventory.number != after+3 || !slices.Equal(numbers, want) ||
		!slices.Equal(kinds, []reportDelivery{{facts: true}, {harnesses: true}, {}}) {
		t.Fatalf("Above number %d the stream sent events %v with AgentStarts at %d, want Facts, HarnessesFound and AgentStarts as %v.",
			after, numbers, inventory.number, want)
	}
	if len(inventory.starts) != 0 {
		t.Fatal("The fresh inventory of a machine without leads held a start.")
	}
	return inventory.number
}

// TestSprintFiveCutoverAdmission runs the revision boundary of the joint
// cutover: a signed peer on the preceding revision gets a refusal, and the real
// runner gets a Welcome on the current revision, replays a retained report and only then
// sends its fresh inventory above both marks.
func TestSprintFiveCutoverAdmission(t *testing.T) {
	t.Parallel()
	shape := readCutoverShape(t)
	target := openCutoverTarget(t)
	record := runCutoverAdmission(t, target)

	commit := os.Getenv(cutoverCommitVariable)
	record.CandidateCommit = commit
	if commit == "" {
		var example cutoverRecord
		if json.Unmarshal(shape.Example, &example) != nil {
			t.Fatal("Could not read the example commit of the shared shape.")
		}
		record.CandidateCommit = example.CandidateCommit
	}
	body, err := json.Marshal(record)
	if err != nil {
		t.Fatal("Could not encode the cutover record.")
	}
	if err := checkCutoverRecord(shape, body); err != nil {
		t.Fatalf("The observed cutover record does not fit the shared shape: %v.", err)
	}
	if commit != "" {
		// The launcher reads this line from the test's own output.
		fmt.Printf("%s%s\n", shape.OutputPrefix, body)
	}
}

func runCutoverAdmission(t *testing.T, target cutoverTarget) cutoverRecord {
	t.Helper()
	var record cutoverRecord

	// The first leg holds every event, so cutting it retains real reports.
	// The second leg holds the events above the retained cutoff until the
	// retained reports are acknowledged.
	var phase atomic.Int32
	var cutoff atomic.Uint64
	retain := make(chan struct{})
	freshHeld := make(chan struct{})
	releaseFresh := sync.OnceFunc(func() { close(freshHeld) })
	defer releaseFresh()
	r := startRelayWithControls(t, target.link, relayControls{holdEvent: func(number uint64) <-chan struct{} {
		switch phase.Load() {
		case 1:
			return retain
		case 2:
			if number > cutoff.Load() {
				return freshHeld
			}
		}
		return nil
	}})

	opts := newClient(t, new(diagnostics))
	id := join(t, target.page, opts, r.address)
	approve(t, target.page, id, "Cutover fixture")
	serverKey := ed25519.PublicKey(readIdentity(t, opts).ServerPublicKey)
	if len(serverKey) != ed25519.PublicKeySize {
		t.Fatal("The enrolled runner did not save the server's signing key.")
	}
	if target.server != nil && !serverKey.Equal(target.server.SigningPublicKey) {
		t.Fatal("The enrolled runner saved another signing key than the server's.")
	}

	refusal := signedOldRevisionExchange(t, target.link, serverKey, opts, id, linkRevision-1, 1)
	requireRevisionRefusal(t, refusal, linkRevision-1)
	record.Refusal.Code, record.Refusal.Reason, record.Refusal.Message = refusal.code, refusal.reason, refusal.message

	phase.Store(1)
	run := startRunner(t, opts)
	first := receive(t, r.legs, "the first leg of the cutover runner")
	firstInventory := freshInventoryAbove(t, first, 0, "held")
	if trace := first.observe(); !trace.welcomed || first.observeSprintFive().welcomeRevision != linkRevision ||
		trace.hello.revision != linkRevision || len(trace.acks) != 0 {
		t.Fatal("The first leg was not an authenticated Open and Welcome with every report held.")
	}
	retained := first.observe().events
	r.blockNew.Store(true)
	first.cut()
	receive(t, first.done, "the first leg to be cut")
	run.stop(t)
	if numbers := readOutboxNumbers(t, opts); !slices.Equal(numbers, retained) ||
		numbers[len(numbers)-1] != firstInventory {
		t.Fatalf("The stopped runner retained events %v, want the held events %v.", numbers, retained)
	}
	if target.db != nil && cutoverMark(t, target.db, id) != 0 {
		t.Fatal("A held report of the cut leg reached the server.")
	}

	cutoff.Store(firstInventory)
	phase.Store(2)
	r.blockNew.Store(false)
	run = startRunner(t, opts)
	second := receive(t, r.legs, "the reconnect of the cutover runner")
	waitForAck(t, second, firstInventory)
	replay := second.observe()
	if !replay.welcomed || second.observeSprintFive().welcomeRevision != linkRevision ||
		replay.hello.revision != linkRevision || replay.hello.machineID != id {
		t.Fatal("The reconnect was not an authenticated Open and Welcome for the fixture machine.")
	}
	if replay.lastEventNumber != firstInventory {
		t.Fatalf("The reconnect Hello named the retained cutoff %d, want the last held event %d.",
			replay.lastEventNumber, firstInventory)
	}
	if slices.ContainsFunc(replay.acks, func(number uint64) bool { return number > firstInventory }) ||
		len(replay.events) < len(retained) || !slices.Equal(replay.events[:len(retained)], retained) {
		t.Fatalf("The reconnect sent events %v and received acknowledgements %v, want the retained events %v first.",
			replay.events, replay.acks, retained)
	}
	for _, report := range sprintFiveReportsAtStage(second, "forwarded") {
		if report.number > firstInventory {
			t.Fatal("A fresh report was forwarded before the retained replay was applied.")
		}
	}
	if target.db != nil && cutoverMark(t, target.db, id) != firstInventory {
		t.Fatal("The retained replay was not applied before the fresh reports.")
	}

	releaseFresh()
	fresh := freshInventoryAbove(t, second, firstInventory, "forwarded")
	waitForAck(t, second, fresh)
	waitForClient(t, target.page, id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	welcome := second.observe()
	if fresh <= welcome.mark || fresh <= welcome.lastEventNumber {
		t.Fatalf("The fresh report %d is not above both the Welcome mark %d and the retained cutoff %d.",
			fresh, welcome.mark, welcome.lastEventNumber)
	}
	if target.db != nil && cutoverMark(t, target.db, id) != fresh {
		t.Fatal("The fresh inventory was not applied after the retained replay.")
	}
	run.stop(t)

	record.LinkRevision = second.observeSprintFive().welcomeRevision
	record.Welcome.LinkRevision = record.LinkRevision
	record.Welcome.LastEventNumber = welcome.mark
	record.RetainedCutoff = welcome.lastEventNumber
	record.FreshReportNumber = fresh
	return record
}
