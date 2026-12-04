package link

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"time"
	"unicode"

	bolt "go.etcd.io/bbolt"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Command is what the store needs to know about a command from the server.
type Command struct {
	ID        string
	ExpiresAt time.Time
}

// Decision says what the caller must do with a command.
type Decision int

const (
	DecisionRun Decision = 1 + iota
	DecisionRunning
	DecisionReplay
	DecisionInterrupted
	DecisionExpired
	// DecisionAdopted runs an earlier process's command of an agent again, through the keeper that
	// this process attached. Its expiry is not checked here: only the keeper knows whether it took
	// the command, and a recorded result comes before every rule of expiry.
	DecisionAdopted
)

const (
	receiptStarted     = "started"
	receiptInterrupted = "interrupted"
	receiptFinished    = "finished"
	receiptAge         = 24 * time.Hour
)

type receipt struct {
	Version         int       `json:"version"`
	ExpiresAt       time.Time `json:"expires_at"`
	State           string    `json:"state"`
	Standing        bool      `json:"standing"`
	LastEventNumber *uint64   `json:"last_event_number"`
	Result          []byte    `json:"result,omitempty"`
	// Start names the start of a command of an agent. The client writes it before it hands the
	// command to the start's keeper, and a later process uses it to ask that keeper again. Only a
	// revision 2 receipt that is started or interrupted holds it.
	Start string `json:"start,omitempty"`
}

type savedResult struct {
	outcome         linkv1.CommandOutcome
	lastEventNumber uint64
	push            *linkv1.PushBranchResult
}

func (r savedResult) replayBytes(decision Decision) []byte {
	if decision == DecisionReplay {
		return []byte{byte(r.outcome)}
	}
	return nil
}

func readReceipt(data []byte, maxResult int) (receipt, []byte, bool) {
	if !uniqueReceiptFields(data) {
		return receipt{}, nil, false
	}

	// Raw fields distinguish absence from explicit null in both formats.
	var fields struct {
		receipt
		Standing        json.RawMessage `json:"standing"`
		LastEventNumber json.RawMessage `json:"last_event_number"`
		Result          json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(data, &fields); err != nil || fields.ExpiresAt.IsZero() {
		return receipt{}, nil, false
	}
	r := fields.receipt
	switch r.Version {
	case 1:
		if fields.Standing != nil || fields.LastEventNumber != nil || r.State == receiptInterrupted {
			return receipt{}, nil, false
		}
	case 2:
		switch string(fields.Standing) {
		case "true":
			r.Standing = true
		case "false":
		default:
			return receipt{}, nil, false
		}
		if r.State == receiptStarted {
			if string(fields.LastEventNumber) != "null" || r.Standing {
				return receipt{}, nil, false
			}
		} else {
			err := json.Unmarshal(fields.LastEventNumber, &r.LastEventNumber)
			if err != nil || r.LastEventNumber == nil || *r.LastEventNumber > math.MaxInt64 {
				return receipt{}, nil, false
			}
		}
	default:
		return receipt{}, nil, false
	}

	if r.Start != "" && (r.Version != 2 || r.State == receiptFinished || !validCommandID(r.Start)) {
		return receipt{}, nil, false
	}
	switch r.State {
	case receiptStarted, receiptInterrupted:
		return r, nil, fields.Result == nil && !r.Standing
	case receiptFinished:
		if len(fields.Result) == 0 || fields.Result[0] != '"' {
			return receipt{}, nil, false
		}
		if err := json.Unmarshal(fields.Result, &r.Result); err != nil ||
			len(r.Result) > maxResult || !validReceiptOutcome(r.Result) ||
			len(r.Result) > 1 && (r.Standing || r.Version == 1) {
			return receipt{}, nil, false
		}
		if r.Standing && linkv1.CommandOutcome(r.Result[0]) != outcomeDone {
			return receipt{}, nil, false
		}
		return r, r.Result, true
	default:
		return receipt{}, nil, false
	}
}

func uniqueReceiptFields(data []byte) bool {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return false
	}
	seen := make(map[string]struct{})
	var value json.RawMessage
	for decoder.More() {
		token, err := decoder.Token()
		name, ok := token.(string)
		if err != nil || !ok {
			return false
		}
		// Go's JSON decoder matches struct fields using simple Unicode case folding.
		name = strings.Map(func(r rune) rune {
			smallest := r
			for candidate := unicode.SimpleFold(r); candidate != r; candidate = unicode.SimpleFold(candidate) {
				smallest = min(smallest, candidate)
			}
			return smallest
		}, name)
		if _, duplicate := seen[name]; duplicate {
			return false
		}
		seen[name] = struct{}{}
		if err := decoder.Decode(&value); err != nil {
			return false
		}
	}
	token, err := decoder.Token()
	return err == nil && token == json.Delim('}')
}

func validReceiptOutcome(result []byte) bool {
	if len(result) == 1 {
		return result[0] >= byte(outcomeDone) && result[0] <= byte(outcomeInterrupted)
	}
	return receiptPush(result) != nil
}

func receiptPush(result []byte) *linkv1.PushBranchResult {
	if len(result) < 2 {
		return nil
	}
	push := &linkv1.PushBranchResult{}
	if proto.Unmarshal(result[1:], push) != nil || len(push.ProtoReflect().GetUnknown()) != 0 {
		return nil
	}
	outcome := linkv1.CommandOutcome(result[0])
	if remote := push.GetGitRemote(); remote != nil {
		if validCheckoutPushReceipt(outcome, push, remote) {
			return push
		}
		return nil
	}
	switch outcome {
	case outcomeDone:
		if validPushReceiptObject(push.GetRemoteCommit()) && push.GetFailure() == "" {
			return push
		}
	case outcomeFailed:
		if push.GetRemoteCommit() == "" && push.GetPublished() == 0 && push.GetFailure() != "" &&
			validReportString(push.GetFailure(), pushFailureLimit) {
			return push
		}
	}
	return nil
}

func validCheckoutPushReceipt(outcome linkv1.CommandOutcome, push *linkv1.PushBranchResult, remote *linkv1.GitRemoteResult) bool {
	if len(remote.ProtoReflect().GetUnknown()) != 0 || remote.Head != nil && !validPushReceiptObject(remote.GetHead()) {
		return false
	}
	switch state := remote.GetState(); {
	case state == linkv1.GitRemoteState_GIT_REMOTE_STATE_SUCCEEDED || state == linkv1.GitRemoteState_GIT_REMOTE_STATE_UP_TO_DATE:
		return outcome == outcomeDone && push.GetFailure() == "" && validPushReceiptObject(push.GetLocalCommit()) &&
			validPushReceiptObject(push.GetRemoteCommit()) && remote.GetHead() == push.GetRemoteCommit()
	case state >= linkv1.GitRemoteState_GIT_REMOTE_STATE_NO_UPSTREAM && state <= linkv1.GitRemoteState_GIT_REMOTE_STATE_UNSUPPORTED:
		return outcome == outcomeFailed && push.GetPublished() == 0 && push.GetLocalCommit() == "" &&
			push.GetRemoteCommit() == "" && (push.GetFailure() == "" || validReportString(push.GetFailure(), pushFailureLimit))
	default:
		return false
	}
}

func validPushReceiptObject(id string) bool {
	return (len(id) == 40 || len(id) == 64) && strings.Trim(id, "0123456789abcdef") == ""
}

func (r receipt) watermark() uint64 {
	if r.LastEventNumber != nil {
		return *r.LastEventNumber
	}
	return 0
}

// prepareRun seals the starts left by the previous process before new appends.
func (s *Store) prepareRun() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(); err != nil {
		return err
	}
	watermark := s.events.next - 1
	seals, err := s.inheritedReceiptSeals(watermark, watermark)
	if err != nil || len(seals) == 0 {
		return err
	}
	return s.update(func(tx *bolt.Tx) error { return writeReceiptSeals(tx, seals) })
}

type receiptSeal struct {
	key  string
	data []byte
}

// inheritedReceiptSeals checks saved receipts and prepares the interrupted ones.
// The caller holds the store lock.
func (s *Store) inheritedReceiptSeals(watermark, last uint64) ([]receiptSeal, error) {
	if watermark > last || last > math.MaxInt64 {
		return nil, ErrStoreDamaged
	}
	var seals []receiptSeal
	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(receiptsBucket).ForEach(func(key, data []byte) error {
			r, _, valid := readReceipt(data, s.opts.MaxResultBytes)
			if !validCommandID(string(key)) || !valid || r.watermark() > last {
				return ErrStoreDamaged
			}
			if _, running := s.running[string(key)]; running || r.Version != 2 || r.State != receiptStarted {
				return nil
			}
			r.State = receiptInterrupted
			r.LastEventNumber = &watermark
			sealed, err := json.Marshal(r)
			if err != nil {
				return ErrStoreDamaged
			}
			seals = append(seals, receiptSeal{key: string(key), data: sealed})
			return nil
		})
	})
	return seals, err
}

func writeReceiptSeals(tx *bolt.Tx, seals []receiptSeal) error {
	bucket := tx.Bucket(receiptsBucket)
	for _, seal := range seals {
		if err := bucket.Put([]byte(seal.key), seal.data); err != nil {
			return err
		}
	}
	return nil
}

// Begin records a new command before returning DecisionRun. It reports an adopted command as
// DecisionRun; the command handler tells the two apart through begin.
func (s *Store) Begin(c Command, now time.Time) (Decision, []byte, error) {
	decision, result, err := s.begin(c, now, s.keptInheritedStart(c.ID))
	if decision == DecisionAdopted {
		decision = DecisionRun
	}
	return decision, result.replayBytes(decision), err
}

// begin decides a command. kept is keptInheritedStart's answer for the command. The caller asks
// the runner for it while it holds neither the store's lock nor the filter's, because the runner's
// lock comes before both: the runner commits its inventory and a release under its own lock
// (issue 1872).
func (s *Store) begin(c Command, now time.Time, kept string) (Decision, savedResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(); err != nil {
		return 0, savedResult{}, err
	}
	if !validReceiptCommand(c) || now.IsZero() {
		return 0, savedResult{}, ErrInvalidCommand
	}

	decision, result, err := s.findReceipt(c.ID)
	if err == nil && decision == DecisionInterrupted && kept != "" {
		adopted, err := s.adoptReceipt(c.ID, kept)
		if err != nil {
			return 0, savedResult{}, err
		}
		if adopted {
			return DecisionAdopted, savedResult{}, nil
		}
	}
	if err != nil || decision != 0 {
		return decision, result, err
	}
	if !now.Before(c.ExpiresAt) {
		return DecisionExpired, savedResult{}, nil
	}

	data, err := json.Marshal(receipt{Version: 2, ExpiresAt: c.ExpiresAt.UTC(), State: receiptStarted})
	if err != nil {
		return 0, savedResult{}, ErrInvalidCommand
	}
	if err := s.update(func(tx *bolt.Tx) error {
		return tx.Bucket(receiptsBucket).Put([]byte(c.ID), data)
	}); err != nil {
		return 0, savedResult{}, err
	}
	s.running[c.ID] = c.ExpiresAt
	return DecisionRun, savedResult{}, nil
}

// setKeptStarts gives the store the runner's answer whether the keeper of a start that this
// process attached is still attached. The process sets it once, before the first command.
func (s *Store) setKeptStarts(kept func(start string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keptStart = kept
}

// keptInheritedStart returns the start of an earlier process's command of an agent, when the
// keeper of that start is attached to this process. Such a command is handed to the keeper again
// instead of being answered as interrupted. It returns "" otherwise.
func (s *Store) keptInheritedStart(id string) string {
	s.mu.Lock()
	kept := s.keptStart
	var start string
	if kept != nil && s.ready() == nil {
		_ = s.db.View(func(tx *bolt.Tx) error {
			r, _, valid := readReceipt(tx.Bucket(receiptsBucket).Get([]byte(id)), s.opts.MaxResultBytes)
			if _, running := s.running[id]; valid && !running && r.State == receiptInterrupted {
				start = r.Start
			}
			return nil
		})
	}
	s.mu.Unlock()
	if start == "" || !kept(start) {
		return ""
	}
	return start
}

// adoptReceipt makes an interrupted command of an agent a command that this process runs. Its
// receipt is started again, with its start, so that a later process can hand it to the keeper once
// more. The caller holds the store lock. It reports false when the receipt changed in between.
func (s *Store) adoptReceipt(id, start string) (bool, error) {
	var r receipt
	adoptable := false
	if err := s.db.View(func(tx *bolt.Tx) error {
		var valid bool
		r, _, valid = readReceipt(tx.Bucket(receiptsBucket).Get([]byte(id)), s.opts.MaxResultBytes)
		adoptable = valid && r.Version == 2 && r.State == receiptInterrupted && r.Start == start
		return nil
	}); err != nil || !adoptable {
		return false, err
	}
	data, err := json.Marshal(receipt{Version: 2, ExpiresAt: r.ExpiresAt.UTC(), State: receiptStarted, Start: start})
	if err != nil {
		return false, ErrInvalidCommand
	}
	if err := s.update(func(tx *bolt.Tx) error {
		return tx.Bucket(receiptsBucket).Put([]byte(id), data)
	}); err != nil {
		return false, err
	}
	s.running[id] = r.ExpiresAt
	return true, nil
}

// markAgentCommand writes the start of a running command of an agent into its receipt. The link
// calls it before the runner hands the command to the start's keeper.
func (s *Store) markAgentCommand(id, start string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(); err != nil {
		return err
	}
	if _, running := s.running[id]; !running || !validCommandID(start) {
		// Only a command that this process runs has a receipt to mark. The runner refuses a
		// command whose start is not a canonical identifier.
		return nil
	}
	var r receipt
	var valid bool
	if err := s.db.View(func(tx *bolt.Tx) error {
		r, _, valid = readReceipt(tx.Bucket(receiptsBucket).Get([]byte(id)), s.opts.MaxResultBytes)
		return nil
	}); err != nil {
		return err
	}
	if !valid || r.Version != 2 || r.State != receiptStarted {
		return ErrStoreDamaged
	}
	if r.Start == start {
		return nil
	}
	r.Start = start
	data, err := json.Marshal(r)
	if err != nil {
		return ErrInvalidCommand
	}
	return s.update(func(tx *bolt.Tx) error {
		return tx.Bucket(receiptsBucket).Put([]byte(id), data)
	})
}

// Decline records an expired command without reserving a start.
func (s *Store) Decline(c Command, result []byte) (Decision, []byte, error) {
	decision, saved, err := s.recordResult(c, result, false, time.Time{})
	if decision == 0 && err == nil {
		decision = DecisionExpired
	}
	return decision, saved.replayBytes(decision), err
}

// recordResult returns an existing decision or records a result without a start.
func (s *Store) recordResult(c Command, result []byte, standing bool, pruneTime time.Time) (Decision, savedResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(); err != nil {
		return 0, savedResult{}, err
	}
	if !validReceiptCommand(c) {
		return 0, savedResult{}, ErrInvalidCommand
	}
	decision, saved, err := s.findReceipt(c.ID)
	if err != nil || decision != 0 {
		return decision, saved, err
	}
	saved, err = s.writeFinishedReceipt(c.ID, c.ExpiresAt, result, standing, pruneTime)
	return 0, saved, err
}

// findReceipt looks up a receipt while the store lock is held.
func (s *Store) findReceipt(id string) (Decision, savedResult, error) {
	key := []byte(id)
	var decision Decision
	var result savedResult
	err := s.db.View(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(receiptsBucket)
		data := bucket.Get(key)
		if data == nil && bucket.Bucket(key) == nil {
			return nil
		}
		r, payload, valid := readReceipt(data, s.opts.MaxResultBytes)
		if !valid || r.watermark() >= s.events.next {
			return ErrStoreDamaged
		}
		switch r.State {
		case receiptFinished:
			decision = DecisionReplay
			result = savedResult{outcome: linkv1.CommandOutcome(payload[0]), lastEventNumber: r.watermark(), push: receiptPush(payload)}
		case receiptInterrupted:
			decision = DecisionInterrupted
			result = savedResult{outcome: outcomeInterrupted, lastEventNumber: r.watermark()}
		case receiptStarted:
			if _, running := s.running[id]; running {
				decision = DecisionRunning
			} else {
				decision = DecisionInterrupted
				if r.Version == 1 {
					result.outcome = outcomeInterrupted
				}
				// An unsealed revision 2 start has no result to send until preparation.
			}
		}
		return nil
	})
	return decision, result, err
}

// Finish stores the command result.
func (s *Store) Finish(id string, result []byte) error {
	_, err := s.finish(id, result, time.Time{})
	return err
}

func (s *Store) finish(id string, result []byte, pruneTime time.Time) (savedResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(); err != nil {
		return savedResult{}, err
	}
	expires, running := s.running[id]
	if !running {
		return savedResult{}, ErrNotRunning
	}
	saved, err := s.writeFinishedReceipt(id, expires, result, false, pruneTime)
	if err != nil {
		return savedResult{}, err
	}
	delete(s.running, id)
	return saved, nil
}

// writeFinishedReceipt saves and prunes receipts in one commit with the lock held.
func (s *Store) writeFinishedReceipt(id string, expires time.Time, result []byte, standing bool, pruneTime time.Time) (savedResult, error) {
	if len(result) > s.opts.MaxResultBytes {
		return savedResult{}, ErrResultTooLarge
	}
	if !validReceiptOutcome(result) || standing && (len(result) != 1 || linkv1.CommandOutcome(result[0]) != outcomeDone) {
		return savedResult{}, ErrInvalidCommand
	}
	watermark := s.events.next - 1
	if watermark > math.MaxInt64 {
		return savedResult{}, ErrStoreDamaged
	}
	data, err := json.Marshal(receipt{
		Version: 2, ExpiresAt: expires.UTC(), State: receiptFinished,
		Standing: standing, LastEventNumber: &watermark, Result: result,
	})
	if err != nil {
		return savedResult{}, ErrInvalidCommand
	}
	if err := s.update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(receiptsBucket)
		if !pruneTime.IsZero() {
			if err := pruneReceipts(bucket, pruneTime.Add(-receiptAge), s.opts.MaxResultBytes, watermark); err != nil {
				return err
			}
		}
		return bucket.Put([]byte(id), data)
	}); err != nil {
		return savedResult{}, err
	}
	return savedResult{outcome: linkv1.CommandOutcome(result[0]), lastEventNumber: watermark, push: receiptPush(result)}, nil
}

func pruneReceipts(bucket *bolt.Bucket, cutoff time.Time, maxResult int, watermark uint64) error {
	var expired []string
	err := bucket.ForEach(func(key, data []byte) error {
		r, _, valid := readReceipt(data, maxResult)
		if !valid || r.watermark() > watermark {
			return ErrStoreDamaged
		}
		if r.State == receiptFinished && !r.Standing && r.ExpiresAt.Before(cutoff) {
			expired = append(expired, string(key))
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, key := range expired {
		if err := bucket.Delete([]byte(key)); err != nil {
			return err
		}
	}
	return nil
}

func validReceiptCommand(c Command) bool {
	return validCommandID(c.ID) && !c.ExpiresAt.IsZero()
}

func validCommandID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return false
			}
		}
	}
	return true
}
