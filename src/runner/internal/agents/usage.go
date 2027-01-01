package agents

// The usage of a harness account, stage 1, part 4 (docs/specs/2026-12-01-account-usage-design.md).
//
// The runner treats the active sign-in of each harness on its machine as one account. It derives
// an opaque account identifier from the harness and a stable local subject with a keyed hash whose
// key never leaves the machine. A description reads the account and its limits once, a start that
// the server bound to an account checks it before the first prompt, a Claude Code session reports
// the limit events that its adapter forwards, and a turn's end carries the tokens of its models.
// The subject, paths, settings, credentials, command text and provider error text stay here.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentreports"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	// usageKeyFile holds the machine's key of account identifiers, in the runner's state folder.
	usageKeyFile = "usage-account.key"
	usageKeySize = 32
	// usageKeyContext separates this hash from any other use of the key.
	usageKeyContext = "lgtm-studio account v1"

	usageLimitCount     = 16
	usageModelRowCount  = 16
	usageWindowKeyLimit = 64
	usageModelLimit     = 128
	usageBasisPointsMax = 10000

	// usageProbeLimit bounds one read of an account, from the guard's launch to the last answer.
	usageProbeLimit = 30 * time.Second
	// usageLineLimit bounds one line of a probe's answer.
	usageLineLimit = 1 << 20
)

var (
	// errUsageUnavailable says that a read found no usable answer. A description still succeeds.
	errUsageUnavailable = errors.New("runner: the account usage could not be read")
	// errHarnessDied says that the harness ended before it answered. It is no answer about the account.
	errHarnessDied = errors.New("runner: the harness died before it answered")
	// errUsageKey says that the machine's key of account identifiers could not be read or made.
	errUsageKey = errors.New("runner: the account key is unusable")
)

// usageHarness returns the slug of a harness. Empty means Claude Code.
func usageHarness(harness string) string {
	if harness == "" {
		return "claude"
	}
	return harness
}

// usageAccount is what one read of a harness's active sign-in found.
type usageAccount struct {
	// subject is the stable local subject of the account. Empty means that the identity is unknown.
	subject string
	// known says that the read succeeded, so that an empty subject is a sign-in without a readable
	// identity, not a failed read.
	known bool
	// limits are the windows of a complete reading. ordinary is the provider's own decision about
	// ordinary usage, or nil. read says that the provider answered the limits at all.
	limits   []*linkv1.AccountLimitReading
	ordinary *bool
	read     bool
	// unread names, for the log, why a known account has no reading.
	unread string
	// sampledAt is when the limit request was sent. A live reading that arrives during the probe
	// is newer, so the server keeps it over the probe's reading (finding m3 of review
	// s1-conform-account-usage).
	sampledAt time.Time
}

// loadUsageKey returns the machine's key of account identifiers. The first call makes it. The
// file belongs to the owner, and only the owner can read it.
func loadUsageKey(stateDir string) ([]byte, error) {
	if !filepath.IsAbs(stateDir) {
		return nil, errUsageKey
	}
	path := filepath.Join(stateDir, usageKeyFile)
	if key, err := readUsageKey(path); err == nil || !errors.Is(err, os.ErrNotExist) {
		return key, err
	}
	key := make([]byte, usageKeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, errUsageKey
	}
	temporary, err := os.CreateTemp(stateDir, ".usage-key-")
	if err != nil {
		return nil, errUsageKey
	}
	name := temporary.Name()
	defer os.Remove(name)
	if _, err := temporary.Write(key); err != nil || temporary.Sync() != nil || temporary.Close() != nil {
		_ = temporary.Close()
		return nil, errUsageKey
	}
	// A key that another process made first wins, so every reader derives the same identifiers.
	if err := os.Link(name, path); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, errUsageKey
	}
	return readUsageKey(path)
}

func readUsageKey(path string) ([]byte, error) {
	file, err := platform.Open(path, os.O_RDONLY, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, os.ErrNotExist
		}
		return nil, errUsageKey
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || !platform.Private(file, info) || info.Size() != usageKeySize {
		return nil, errUsageKey
	}
	key := make([]byte, usageKeySize)
	if _, err := io.ReadFull(file, key); err != nil {
		return nil, errUsageKey
	}
	return key, nil
}

// usageAccountID derives the opaque identifier of an account: 64 lowercase hexadecimal characters.
func usageAccountID(key []byte, harness, subject string) string {
	mac := hmac.New(sha256.New, key)
	for _, part := range []string{usageKeyContext, usageHarness(harness), subject} {
		mac.Write([]byte(part))
		mac.Write([]byte{0})
	}
	return hex.EncodeToString(mac.Sum(nil))
}

// validUsageAccountID accepts 64 lowercase hexadecimal characters.
func validUsageAccountID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for i := range len(id) {
		if c := id[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// validUsageWindowKey accepts an allowlisted machine-readable bucket and slot: lowercase letters,
// digits, underscore, hyphen and dot, at most 64 bytes.
func validUsageWindowKey(key string) bool {
	if key == "" || len(key) > usageWindowKeyLimit {
		return false
	}
	for i := range len(key) {
		if c := key[i]; !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

// usageBasisPoints converts a percentage from 0 through 100 into basis points. A value above 100
// is a used-up window. A negative or undefined value is discarded.
func usageBasisPoints(percent float64) *uint32 {
	if math.IsNaN(percent) || math.IsInf(percent, 0) || percent < 0 {
		return nil
	}
	points := math.Round(percent * 100)
	if points > usageBasisPointsMax {
		points = usageBasisPointsMax
	}
	return proto.Uint32(uint32(points))
}

// usageUnixTime converts Unix seconds into a time. Zero, a negative value and a value beyond the
// year 9999 are discarded.
func usageUnixTime(seconds float64) *timestamppb.Timestamp {
	if math.IsNaN(seconds) || seconds <= 0 || seconds >= 253402300800 {
		return nil
	}
	return timestamppb.New(time.Unix(int64(seconds), 0))
}

// usageWindowMinutes keeps a positive window length that fits the field.
func usageWindowMinutes(minutes float64) *uint32 {
	if math.IsNaN(minutes) || minutes < 1 || minutes > math.MaxUint32 {
		return nil
	}
	return proto.Uint32(uint32(minutes))
}

// normalizeUsageLimits keeps the readings that the contract allows: an allowlisted key that is not
// repeated, a model identifier that the filter allows, basis points within 10,000, a valid reset
// time and a known signal. At most 16 remain.
func normalizeUsageLimits(limits []*linkv1.AccountLimitReading, safe func(string) bool) []*linkv1.AccountLimitReading {
	kept := make([]*linkv1.AccountLimitReading, 0, min(len(limits), usageLimitCount))
	seen := make(map[string]bool, len(limits))
	for _, limit := range limits {
		if len(kept) == usageLimitCount {
			break
		}
		if limit == nil || !validUsageWindowKey(limit.GetKey()) || seen[limit.GetKey()] ||
			limit.ModelId != nil && !usageSafeModel(limit.GetModelId(), safe) ||
			limit.UsedBasisPoints != nil && limit.GetUsedBasisPoints() > usageBasisPointsMax ||
			limit.ResetsAt != nil && !limit.GetResetsAt().IsValid() ||
			limit.GetSignal() < linkv1.LimitSignal_LIMIT_SIGNAL_UNSPECIFIED || limit.GetSignal() > linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED ||
			limit.WindowMinutes != nil && limit.GetWindowMinutes() == 0 {
			continue
		}
		seen[limit.GetKey()] = true
		kept = append(kept, limit)
	}
	return kept
}

func usageSafeModel(model string, safe func(string) bool) bool {
	return acpIdentifier(model, usageModelLimit) && validUsageText(model) && (safe == nil || safe(model))
}

// validUsageText refuses control characters and text that is not UTF-8, as the link does.
func validUsageText(text string) bool {
	for _, r := range text {
		if r < 0x20 || r == 0x7f || r == 0xfffd {
			return false
		}
	}
	return true
}

// usageObservation builds a report of one account. It returns nil without a usable identifier.
func usageObservation(harness, account string, complete bool, limits []*linkv1.AccountLimitReading, ordinary *bool, at time.Time, safe func(string) bool) *linkv1.AccountUsageObserved {
	if !validUsageAccountID(account) {
		return nil
	}
	observed := &linkv1.AccountUsageObserved{
		Harness: usageHarness(harness), AccountId: account, Complete: complete,
		Limits: normalizeUsageLimits(limits, safe), ObservedAt: timestamppb.New(at),
	}
	if ordinary != nil {
		observed.OrdinaryUsageAllowed = proto.Bool(*ordinary)
	}
	return observed
}

// usageTurnRow is the tokens of one model in disjoint categories. A nil count is unknown.
type usageTurnRow struct {
	model                                string
	input, cacheRead, cacheWrite, output *uint64
}

// normalizeTurnUsage keeps at most 16 distinct model rows. A model identifier that the filter
// refuses is dropped, and its counts join the row without a model, which is not priced.
func normalizeTurnUsage(rows []usageTurnRow, safe func(string) bool) []*linkv1.TurnModelUsage {
	var usage []*linkv1.TurnModelUsage
	index := make(map[string]int, len(rows))
	for _, row := range rows {
		if row.input == nil && row.cacheRead == nil && row.cacheWrite == nil && row.output == nil {
			continue
		}
		model := row.model
		if model != "" && !usageSafeModel(model, safe) {
			model = ""
		}
		if at, ok := index[model]; ok {
			merged := usage[at]
			merged.InputTokens = addUsageCount(merged.InputTokens, row.input)
			merged.CacheReadTokens = addUsageCount(merged.CacheReadTokens, row.cacheRead)
			merged.CacheWriteTokens = addUsageCount(merged.CacheWriteTokens, row.cacheWrite)
			merged.OutputTokens = addUsageCount(merged.OutputTokens, row.output)
			continue
		}
		if len(usage) == usageModelRowCount {
			continue
		}
		entry := &linkv1.TurnModelUsage{
			InputTokens: cloneUsageCount(row.input), CacheReadTokens: cloneUsageCount(row.cacheRead),
			CacheWriteTokens: cloneUsageCount(row.cacheWrite), OutputTokens: cloneUsageCount(row.output),
		}
		if model != "" {
			entry.ModelId = proto.String(model)
		}
		index[model] = len(usage)
		usage = append(usage, entry)
	}
	return usage
}

func cloneUsageCount(count *uint64) *uint64 {
	if count == nil {
		return nil
	}
	return proto.Uint64(*count)
}

// addUsageCount adds two counts. A sum with an unknown part is unknown.
func addUsageCount(a, b *uint64) *uint64 {
	if a == nil || b == nil {
		return nil
	}
	if *a > math.MaxUint64-*b {
		return proto.Uint64(math.MaxUint64)
	}
	return proto.Uint64(*a + *b)
}

// usageCount converts a JSON number into a count. A negative, fractional or undefined value is
// unknown.
func usageCount(value *float64) *uint64 {
	if value == nil || math.IsNaN(*value) || *value < 0 || *value != math.Trunc(*value) || *value >= math.MaxUint64 {
		return nil
	}
	return proto.Uint64(uint64(*value))
}

// usageLines reads the lines of a probe's answer, each at most usageLineLimit bytes.
type usageLines struct {
	reader io.Reader
	buffer []byte
	err    error
}

func (l *usageLines) next() ([]byte, error) {
	for {
		if at := bytes.IndexByte(l.buffer, '\n'); at >= 0 {
			line := slices.Clone(l.buffer[:at])
			l.buffer = l.buffer[at+1:]
			return line, nil
		}
		if l.err != nil {
			return nil, l.err
		}
		if len(l.buffer) > usageLineLimit {
			return nil, errUsageUnavailable
		}
		chunk := make([]byte, 32<<10)
		n, err := l.reader.Read(chunk)
		l.buffer = append(l.buffer, chunk[:n]...)
		if err != nil {
			l.err = err
		}
	}
}

// usageReads coalesces overlapping reads of the same harness: a read that starts while another
// read of the harness runs gets that read's result.
type usageReads struct {
	mu       sync.Mutex
	inflight map[string]*usageRead
}

type usageRead struct {
	done    chan struct{}
	account usageAccount
	err     error
}

func (u *usageReads) do(ctx context.Context, harness string, read func(context.Context) (usageAccount, error)) (usageAccount, error) {
	harness = usageHarness(harness)
	u.mu.Lock()
	if u.inflight == nil {
		u.inflight = make(map[string]*usageRead)
	}
	if call := u.inflight[harness]; call != nil {
		u.mu.Unlock()
		select {
		case <-call.done:
			return call.account, call.err
		case <-ctx.Done():
			return usageAccount{}, ctx.Err()
		}
	}
	call := &usageRead{done: make(chan struct{})}
	u.inflight[harness] = call
	u.mu.Unlock()
	call.account, call.err = read(ctx)
	u.mu.Lock()
	delete(u.inflight, harness)
	u.mu.Unlock()
	close(call.done)
	return call.account, call.err
}

// usageExchange writes and reads the lines of one probe. Its context's end closes both pipes.
type usageExchange struct {
	process *guardProcess
	lines   *usageLines
	stop    func() bool
}

func (e *usageExchange) start(ctx context.Context) {
	if e.lines != nil {
		return
	}
	e.lines = &usageLines{reader: e.process.Output}
	process := e.process
	e.stop = context.AfterFunc(ctx, func() {
		_ = process.Input.Close()
		_ = process.Output.Close()
	})
}

func (e *usageExchange) close() {
	if e.stop != nil {
		e.stop()
	}
}

func (e *usageExchange) send(ctx context.Context, message any) error {
	e.start(ctx)
	frame, err := json.Marshal(message)
	if err != nil {
		return errUsageUnavailable
	}
	if _, err := e.process.Input.Write(append(frame, '\n')); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errHarnessDied
	}
	return nil
}

func (e *usageExchange) receive(ctx context.Context) ([]byte, error) {
	e.start(ctx)
	line, err := e.lines.next()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, errUsageUnavailable) {
			return nil, err
		}
		return nil, errHarnessDied
	}
	return line, nil
}

// sortUsageLimits orders readings by key, so that a report does not depend on map order.
func sortUsageLimits(limits []*linkv1.AccountLimitReading) {
	slices.SortFunc(limits, func(a, b *linkv1.AccountLimitReading) int { return strings.Compare(a.GetKey(), b.GetKey()) })
}

// accountReads coalesces the overlapping reads of one harness in this process. The key holds the
// state folder, so that runners of separate folders do not share a read.
var accountReads usageReads

// usageLaunchFor returns the launch that reads the account of a harness, or false when the launch
// has no verified program for it.
func usageLaunchFor(harness string, launch adapterLaunch) (adapterLaunch, bool) {
	profile := harnessProfileOf(harness)
	if profile == nil || profile.usageLaunch == nil || profile.readAccount == nil {
		return adapterLaunch{}, false
	}
	return profile.usageLaunch(launch)
}

// readAccount reads the active sign-in of the describer's harness, and its limits when withLimits
// is set. An unavailable account finds nothing, so that a signed-in description still succeeds.
// An adapter refusal or a process group that could not be proven gone is an error. The check of a start,
// which sets no withLimits, also gets the error of a harness that gave no answer at all.
func (d *describer) readAccount(ctx context.Context, launch adapterLaunch, withLimits bool) (usageAccount, error) {
	usage, ok := usageLaunchFor(d.harness, launch)
	if !ok {
		return usageAccount{}, nil
	}
	read := func(ctx context.Context) (usageAccount, error) {
		var account usageAccount
		err := d.guarded(ctx, usage, usageProbeLimit, func(ctx context.Context, process *guardProcess, _ *os.File) error {
			var err error
			account, err = harnessProfileOf(d.harness).readAccount(ctx, process, withLimits)
			return err
		})
		switch {
		case errors.Is(err, errGuardUnproved), errors.Is(err, errGuardAdapter), errors.Is(err, acpSignedOut), signInDiagnostic(err) != "":
			return usageAccount{}, err
		case err != nil && !withLimits && !errors.Is(err, errUsageUnavailable):
			return usageAccount{}, err
		case err != nil:
			return usageAccount{}, nil
		}
		return account, nil
	}
	if !withLimits {
		return read(ctx)
	}
	key := d.stateDir + "\x00" + usageHarness(d.harness)
	if s := launch.SignIn; s != nil {
		key += "\x00" + s.SignInID + "\x00" + strconv.FormatUint(s.CredentialRevision, 10)
	}
	return accountReads.do(ctx, key, read)
}

// A missing identity cannot replace an earlier verified binding.
func (d *describer) attachUsage(ctx context.Context, launch adapterLaunch, description *linkv1.HarnessDescription) error {
	account, err := d.readAccount(ctx, launch, true)
	if err != nil || !account.known {
		return err
	}
	if account.subject == "" {
		return nil
	}
	key, err := loadUsageKey(d.stateDir)
	if err != nil {
		return nil
	}
	id := usageAccountID(key, d.harness, account.subject)
	description.AccountId = proto.String(id)
	if account.read {
		description.AccountUsage = usageObservation(d.harness, id, true, account.limits, account.ordinary, account.sampledAt, d.filter.SafeKey)
		if d.signInID != "" {
			// The reading names the sign-in that the description used (stage 2, part 6, rule 47).
			description.AccountUsage.SignInId = proto.String(d.signInID)
		}
		if proto.Size(description) > harnessDescriptionLimit {
			description.AccountUsage = nil
		}
	}
	return nil
}

// harnessDied reports whether an account check ended because its harness did not start or died.
func harnessDied(err error) bool {
	return errors.Is(err, errHarnessDied) || errors.Is(err, errGuardStart)
}

// checkStartAccount checks the account that the server bound a new start to, before the start's
// process is launched and its first prompt written. A resume keeps its binding.
// Expired Claude profiles also get one prompt-free chance to renew on resume.
func (r *Runner) checkStartAccount(ctx context.Context, l *lead, request *linkv1.StartAgent) linkv1.AgentReportReason {
	l.preparationRefusal = ""
	if r.opts.keeperCheckout != nil {
		return startPrepared
	}
	original := r.accountSignIn(l)
	renew := request.GetHarness() == claudeHarness && original.needsClaudeRenewal() && r.opts.SignInStore != nil
	bound := request.AccountId != nil && (request.ResumeSessionId == nil || renew)
	if !bound && !renew {
		return startPrepared
	}
	harness := request.GetHarness()
	var launch adapterLaunch
	var err error
	switch {
	case r.opts.Launch != nil:
		launch, err = r.opts.Launch(ctx, l.id, request)
	case r.resolver(harness) != nil:
		launch, err = r.resolver(harness)(ctx, false)
	default:
		err = errGuardAdapter
	}
	if err != nil {
		return startupReason(errGuardAdapter)
	}
	d := describer{
		harness: profileHarness(harness), stateDir: r.opts.StateDir, helper: r.opts.HelperExecutable, env: r.opts.Env,
		filter: r.opts.Filter, start: r.opts.StartGuard, startupLimit: r.opts.GuardStartupLimit,
		signIns: r.opts.SignIns, signInStore: r.opts.SignInStore, stageRenewal: true,
	}
	if request.GetGlobalChat() {
		// The account probe uses a fresh directory and the same restricted file
		// and environment policy as the agent it is checking.
		d.start = func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
			i := r.opts.Isolation
			result, digest, ok := i.startIsolation(request)
			if !ok {
				return nil, errIsolationUnavailable
			}
			folder := spec.Directory.Name()
			checked, err := i.attach(spec.Launch, result, digest, filepath.Base(folder), folder, "", nil, true)
			if err != nil {
				return nil, err
			}
			spec.Launch = checked
			return r.opts.StartGuard(ctx, spec)
		}
	}
	if signInHarness(harness) {
		// The account of the start's sign-in, read in a new harness folder (harness_home.go).
		launch.SignIn = original
		if original != nil {
			if err := validatePolicyCredentials(request, original); err != nil {
				return startupReason(err)
			}
			material := *original
			launch.SignIn = &material
		}
	}
	if renew {
		var unlock func()
		unlock, err = d.claimClaudeRenewal(ctx, original)
		if err == nil {
			defer unlock()
			err = d.renewClaude(ctx, launch)
		}
	}
	var account usageAccount
	if err == nil && bound {
		silent := func(err error) bool {
			return harnessDied(err) || errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil
		}
		account, err = d.readAccount(ctx, launch, false)
		if err == nil && account.subject == "" || silent(err) {
			// An answer that names no account, such as the one of a signed-out harness, stands when the
			// second read gets no answer.
			answered := err == nil && account.known
			again, againErr := d.readAccount(ctx, launch, false)
			if !answered || !silent(againErr) {
				account, err = again, againErr
			}
		}
	}
	if harnessDied(err) {
		if r.opts.Logger != nil {
			r.opts.Logger.WarnContext(ctx, "agent_account_check_died", "message", "The harness did not start or died during the account check.",
				"agent", l.agent, "start", l.id, "harness", usageHarness(harness), "error", err)
		}
		return linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHECK_DIED
	}
	if errors.Is(err, errGuardUnproved) && r.opts.Logger != nil {
		r.opts.Logger.WarnContext(ctx, "agent_account_check_unproved", "message", "The processes of the account check did not end in time.",
			"agent", l.agent, "start", l.id, "harness", usageHarness(harness))
	}
	if errors.Is(err, errGuardAdapter) {
		l.accountRefusal = guardAdapterRefusal(err)
		if l.accountRefusal == "" {
			l.accountRefusal = "The guard refused the adapter."
		}
		return reasonOther
	}
	if detail := signInDiagnostic(err); detail != "" {
		l.preparationRefusal = detail
		return reasonOther
	}
	if err != nil {
		return startupReason(err)
	}
	if ctx.Err() != nil {
		return startupReason(ctx.Err())
	}
	if bound {
		key, keyErr := loadUsageKey(r.opts.StateDir)
		switch {
		case account.subject == "":
			l.preparationRefusal = agentreports.IdentityUnreadable
			return reasonOther
		case keyErr != nil:
			l.preparationRefusal = "Studio could not read the local account verification key. Check the runner storage and retry."
			return reasonOther
		case !hmac.Equal([]byte(usageAccountID(key, harness, account.subject)), []byte(request.GetAccountId())):
			l.preparationRefusal = "The harness returned a different account. Select the original sign-in in Harnesses."
		}
		if l.preparationRefusal != "" {
			return linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED
		}
	}
	if original != nil && len(original.ClaudeCredentials) > 0 && !bytes.Equal(original.ClaudeCredentials, launch.SignIn.ClaudeCredentials) {
		document := launch.SignIn.ClaudeCredentials
		revision, err := saveClaudeRenewal(ctx, d.signIns, d.signInStore, original, document)
		if err != nil {
			l.preparationRefusal = signInDiagnostic(err)
			return reasonOther
		}
		r.mu.Lock()
		next := *l.signIn
		next.ClaudeCredentials, next.ClaudeSyncRevision = document, revision
		l.signIn = &next
		r.mu.Unlock()
		if prepareClaudeCredentials(next.Home, document) != nil {
			l.preparationRefusal = "Studio saved the renewed sign-in but could not prepare the agent folder. Retry the start."
			return reasonOther
		}
	}
	return startPrepared
}

// acpQuotaRow is one row of a prompt response's _meta.quota.model_usage. Both pinned adapters use
// one shape. Claude Code's inputTokens excludes cache reads and writes, which it reports apart.
// Codex's inputTokens includes cachedInputTokens, its outputTokens includes reasoning, and it has no
// cache writes. Pinned claude-agent-acp 0.113.0 src/session-usage.ts quotaMeta, and codex-acp 2.12.1
// src/CodexAcpServer.ts buildQuotaMeta.
type acpQuotaRow struct {
	Model      string
	TokenCount *acpQuotaCount
}

// acpQuotaCount is a row's token_count. A missing count is nil.
type acpQuotaCount struct {
	InputTokens, CachedInputTokens, CachedWriteTokens, OutputTokens *float64
}

// readACPQuota reads _meta.quota of a prompt response field by field, so that no value is
// buffered beyond a scalar. A changed shape leaves the turn without counts.
func readACPQuota(d *acpDecoder, rows *[]acpQuotaRow) error {
	return acpReadFields(d, 3, func(key string) (bool, error) {
		if key != "model_usage" {
			return false, nil
		}
		if next, err := d.peek(); err != nil || next != '[' {
			return false, err
		}
		var parsed []acpQuotaRow
		err := acpReadArray(d, func() error {
			var row acpQuotaRow
			err := acpReadFields(d, 5, func(key string) (bool, error) {
				switch key {
				case "model":
					return true, acpReadScalar(d, 6, func(raw []byte) error {
						_ = json.Unmarshal(raw, &row.Model)
						return nil
					})
				case "token_count":
					row.TokenCount = &acpQuotaCount{}
					return true, acpReadFields(d, 6, func(key string) (bool, error) {
						var target **float64
						switch key {
						case "inputTokens":
							target = &row.TokenCount.InputTokens
						case "cachedInputTokens":
							target = &row.TokenCount.CachedInputTokens
						case "cachedWriteTokens":
							target = &row.TokenCount.CachedWriteTokens
						case "outputTokens":
							target = &row.TokenCount.OutputTokens
						default:
							return false, nil
						}
						return true, acpReadScalar(d, 7, func(raw []byte) error {
							var value float64
							if json.Unmarshal(raw, &value) == nil {
								*target = &value
							}
							return nil
						})
					})
				}
				return false, nil
			})
			if err == nil && len(parsed) < 4*usageModelRowCount {
				parsed = append(parsed, row)
			}
			return err
		})
		if err == nil {
			*rows = parsed
		}
		return true, err
	})
}

func readAntigravityUsage(d *acpDecoder, count *acpQuotaCount) error {
	return acpReadFields(d, 2, func(key string) (bool, error) {
		var target **float64
		switch key {
		case "inputTokens":
			target = &count.InputTokens
		case "outputTokens":
			target = &count.OutputTokens
		case "cachedReadTokens":
			target = &count.CachedInputTokens
		case "cachedWriteTokens":
			target = &count.CachedWriteTokens
		default:
			return false, nil
		}
		return true, acpReadScalar(d, 3, func(raw []byte) error {
			var value float64
			if json.Unmarshal(raw, &value) == nil {
				*target = &value
			}
			return nil
		})
	})
}

// turnUsageRows converts the quota rows of one turn into disjoint categories.
func turnUsageRows(harness string, quota []acpQuotaRow) []usageTurnRow {
	profile := harnessProfileOf(harness)
	if profile == nil || profile.noTurnUsage {
		return nil
	}
	rows := make([]usageTurnRow, 0, len(quota))
	for _, entry := range quota {
		count := entry.TokenCount
		if count == nil {
			continue
		}
		row := usageTurnRow{model: entry.Model, cacheRead: usageCount(count.CachedInputTokens), output: usageCount(count.OutputTokens)}
		input := usageCount(count.InputTokens)
		if profile.inputHoldsCacheReads {
			if input != nil && row.cacheRead != nil && *input >= *row.cacheRead {
				row.input = proto.Uint64(*input - *row.cacheRead)
			}
		} else {
			row.input = input
		}
		if profile.noCacheWrites {
			row.cacheWrite = proto.Uint64(0)
		} else {
			row.cacheWrite = usageCount(count.CachedWriteTokens)
		}
		rows = append(rows, row)
	}
	return rows
}

// keepTurnUsage holds the counts of an ended turn until its terminal report takes them.
func (s *acpSession) keepTurnUsage(turn chan linkv1.TurnOutcome, quota []acpQuotaRow) {
	if len(quota) == 0 {
		return
	}
	usage := normalizeTurnUsage(turnUsageRows(s.harness, quota), s.filter.SafeKey)
	if len(usage) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.turnUsage == nil {
		s.turnUsage = make(map[<-chan linkv1.TurnOutcome][]*linkv1.TurnModelUsage)
	}
	s.turnUsage[turn] = usage
}

// takeTurnUsage returns the counts of the turn whose outcome reply carried, once.
func (s *acpSession) takeTurnUsage(reply <-chan linkv1.TurnOutcome) []*linkv1.TurnModelUsage {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	usage := s.turnUsage[reply]
	delete(s.turnUsage, reply)
	return usage
}

// tapUsage reads a usage_update of the session without consuming the frame, which the output
// decoder reads as before: the forwarded rate-limit event of Claude Code, and the reading of the
// context of both harnesses (context_use.go). Only a frame that is complete within the reader's
// buffer is read, and a usage_update is far smaller.
func (s *acpSession) tapUsage(reader *bufio.Reader, session string) {
	profile := harnessProfileOf(s.harness)
	limits := profile != nil && profile.limitsInUsageUpdates && s.setup.Limits != nil
	if !limits && s.setup.Context == nil {
		return
	}
	buffered, _ := reader.Peek(reader.Buffered())
	if !bytes.Contains(buffered, []byte(`"usage_update"`)) {
		return
	}
	for {
		if at := bytes.IndexByte(buffered, '\n'); at >= 0 {
			update, read := readUsageUpdate(buffered[:at], session)
			if !read {
				return
			}
			if raw, ok := update.meta["_claude/rateLimit"]; limits && ok {
				if reading := claudeRateLimit(raw); reading != nil {
					s.setup.Limits(reading)
				}
			}
			if s.setup.Context != nil {
				used, size, ok := update.contextReading()
				if !ok {
					// A reading without a whole used and size is dropped as an invalid one.
					used, size = 0, 0
				}
				s.setup.Context.observe(used, size)
			}
			return
		}
		if len(buffered) >= reader.Size() {
			return
		}
		// Waiting for one more byte waits only for the rest of this frame's own line.
		var err error
		if buffered, err = reader.Peek(len(buffered) + 1); err != nil {
			return
		}
		buffered, _ = reader.Peek(reader.Buffered())
	}
}

// runnerUsage holds what the runner's agent supervisor knows of the accounts of its starts.
type runnerUsage struct {
	mu sync.Mutex
	// starts maps a start to the harness and account that the server bound it to.
	starts map[string]usageBinding
	// signIns maps a bound start to the sign-in that it runs with.
	signIns map[string]string
	// rejectedUntil maps a harness and account to the latest reset of a window that a live reading
	// rejected.
	rejectedUntil map[usageBinding]time.Time
	nextRefresh   map[usageBinding]time.Time
}

type usageBinding struct {
	harness, account string
}

func (u *runnerUsage) bind(start, harness, account string) {
	u.bindSignIn(start, harness, account, "")
}

// bindSignIn binds a start that runs with a sign-in, whose reread of its account uses that sign-in.
func (u *runnerUsage) bindSignIn(start, harness, account, signIn string) {
	if !validUsageAccountID(account) {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.starts == nil {
		u.starts = make(map[string]usageBinding)
	}
	u.starts[start] = usageBinding{usageHarness(harness), account}
	if signIn != "" {
		if u.signIns == nil {
			u.signIns = make(map[string]string)
		}
		u.signIns[start] = signIn
	}
}

// forget drops the binding of a start that ended.
func (u *runnerUsage) forget(start string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.starts, start)
	delete(u.signIns, start)
}

// limitSink returns the receiver of a session's live rate-limit events. Each event becomes a
// sparse report of the start's bound account, and a later event of the same window replaces one
// that waits. A start without a binding reports nothing.
func (r *Runner) limitSink(harness, account string) func(*linkv1.AccountLimitReading) {
	return r.signInLimitSink(harness, account, "", 0)
}

// signInLimitSink is limitSink for a start that runs with a sign-in, which names it in each report
// (stage 2, part 6, rule 47).
func (r *Runner) signInLimitSink(harness, account, signIn string, revision uint64) func(*linkv1.AccountLimitReading) {
	if !validUsageAccountID(account) {
		return nil
	}
	var mu sync.Mutex
	waiting := map[string]*linkv1.AccountLimitReading{}
	sending := false
	return func(reading *linkv1.AccountLimitReading) {
		mu.Lock()
		waiting[reading.GetKey()] = reading
		if sending {
			mu.Unlock()
			return
		}
		r.mu.Lock()
		closing := r.closing
		if !closing {
			r.workers.Add(1)
		}
		r.mu.Unlock()
		if closing {
			mu.Unlock()
			return
		}
		sending = true
		mu.Unlock()
		go func() {
			defer r.workers.Done()
			for {
				mu.Lock()
				if len(waiting) == 0 || r.ctx.Err() != nil {
					sending = false
					mu.Unlock()
					return
				}
				limits := make([]*linkv1.AccountLimitReading, 0, len(waiting))
				for _, waited := range waiting {
					limits = append(limits, waited)
				}
				waiting = map[string]*linkv1.AccountLimitReading{}
				mu.Unlock()
				sortUsageLimits(limits)
				observed := usageObservation(harness, account, false, limits, nil, time.Now(), r.opts.Filter.SafeKey)
				if signIn != "" {
					observed.SignInId = proto.String(signIn)
					observed.CredentialRevision = revision
				}
				if len(observed.GetLimits()) != 0 {
					_, _ = r.emit(r.ctx, &linkv1.Event{
						HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AccountUsageObserved{AccountUsageObserved: observed},
					})
				}
			}
		}()
	}
}

// A turn may carry a token count but no plan percentages. Refresh outside the
// turn, once per active account every five minutes, even across many workers.
// An unexplained refusal still gets its immediate check.
func (u *runnerUsage) refreshAfter(turn *linkv1.TurnEnded, now time.Time) (usageBinding, string, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	start := turn.GetStartId()
	binding, bound := u.starts[start]
	signIn := u.signIns[start]
	if !bound || now.Before(u.rejectedUntil[binding]) {
		return usageBinding{}, "", false
	}
	switch turn.GetOutcome() {
	case linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT:
		return binding, signIn, true
	case linkv1.TurnOutcome_TURN_OUTCOME_FINISHED:
		if signIn == "" || (binding.harness != claudeHarness && binding.harness != codexHarness) || now.Before(u.nextRefresh[binding]) {
			return usageBinding{}, "", false
		}
		if u.nextRefresh == nil {
			u.nextRefresh = make(map[usageBinding]time.Time)
		}
		for key, until := range u.nextRefresh {
			if !now.Before(until) {
				delete(u.nextRefresh, key)
			}
		}
		u.nextRefresh[binding] = now.Add(5 * time.Minute)
		return binding, signIn, true
	}
	return usageBinding{}, "", false
}

// observeUsage watches the numbered reports of the runner's agent supervisor. A live rejection records its
// reset. A turn that ended with no usage left, without a rejection whose reset is still ahead,
// asks for one bounded reread of its start's account.
func (r *Runner) observeUsage(emit func(context.Context, *linkv1.Event) (uint64, error)) func(context.Context, *linkv1.Event) (uint64, error) {
	return func(ctx context.Context, event *linkv1.Event) (uint64, error) {
		number, err := emit(ctx, event)
		if err == nil && number != 0 {
			r.usageReported(event)
		}
		return number, err
	}
}

func (r *Runner) usageReported(event *linkv1.Event) {
	u := &r.usage
	switch report := event.GetReport().(type) {
	case *linkv1.Event_AccountUsageObserved:
		observed := report.AccountUsageObserved
		key := usageBinding{observed.GetHarness(), observed.GetAccountId()}
		for _, limit := range observed.GetLimits() {
			if limit.GetSignal() != linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED || limit.ResetsAt == nil {
				continue
			}
			u.mu.Lock()
			if u.rejectedUntil == nil {
				u.rejectedUntil = make(map[usageBinding]time.Time)
			}
			if at := limit.GetResetsAt().AsTime(); at.After(u.rejectedUntil[key]) {
				u.rejectedUntil[key] = at
			}
			u.mu.Unlock()
		}
	case *linkv1.Event_TurnEnded:
		if binding, signIn, ok := u.refreshAfter(report.TurnEnded, time.Now()); ok {
			r.rereadUsage(binding, signIn)
		}
	case *linkv1.Event_AgentEnded:
		u.forget(report.AgentEnded.GetStartId())
	case *linkv1.Event_AgentStartFailed:
		u.forget(report.AgentStartFailed.GetStartId())
	}
}

// rereadUsage reports the limits while the harness is still signed in with the bound account. A start
// with a sign-in reads its account with the sign-in's token, fetched again, in a new harness folder.
func (r *Runner) rereadUsage(binding usageBinding, signIn string) {
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return
	}
	r.workers.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.workers.Done()
		ctx, cancel := context.WithTimeout(r.ctx, usageProbeLimit+acpCleanupLimit)
		defer cancel()
		harness := profileHarness(binding.harness)
		var launch adapterLaunch
		var err error
		switch {
		case r.opts.Launch != nil:
			launch, err = r.opts.Launch(ctx, "", nil)
		case r.resolver(binding.harness) != nil:
			launch, err = r.resolver(binding.harness)(ctx, false)
		default:
			return
		}
		if err != nil {
			return
		}
		d := describer{
			harness: harness, stateDir: r.opts.StateDir, helper: r.opts.HelperExecutable, env: r.opts.Env,
			filter: r.opts.Filter, start: r.opts.StartGuard, startupLimit: r.opts.GuardStartupLimit,
			signIns: r.opts.SignIns, signInStore: r.opts.SignInStore,
		}
		if signIn != "" && signInHarness(binding.harness) {
			fetched, err := fetchHarnessSignIn(ctx, r.opts.SignIns, r.opts.StateDir, binding.harness, signIn)
			if err != nil {
				return
			}
			launch.SignIn = fetched
		}
		account, err := d.readAccount(ctx, launch, true)
		if err != nil || account.subject == "" || !account.read {
			if err == nil && account.unread != "" && r.opts.Logger != nil {
				r.opts.Logger.Warn("account_usage_unread", "harness", binding.harness, "reason", account.unread)
			}
			return
		}
		key, err := loadUsageKey(r.opts.StateDir)
		if err != nil || usageAccountID(key, binding.harness, account.subject) != binding.account {
			return
		}
		observed := usageObservation(binding.harness, binding.account, true, account.limits, account.ordinary, account.sampledAt, r.opts.Filter.SafeKey)
		if signIn != "" {
			observed.SignInId = proto.String(signIn)
			if launch.SignIn != nil {
				observed.CredentialRevision = launch.SignIn.CredentialRevision
			}
		}
		_, _ = r.emit(ctx, &linkv1.Event{
			HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AccountUsageObserved{AccountUsageObserved: observed},
		})
	}()
}

// Let the pinned adapter perform its normal authentication without a prompt.
// If it reports the old signed-out state while rotating, verify the new file
// once in a fresh home. Never retry a refusal with the same credentials.
func (d *describer) renewClaude(ctx context.Context, launch adapterLaunch) error {
	probe := func() error {
		return d.guarded(ctx, launch, usageProbeLimit, func(ctx context.Context, process *guardProcess, dir *os.File) error {
			session, err := openHarnessSession(ctx, process, dir, d.harness, "")
			if err == nil && !session.signedIn() {
				return acpSignedOut
			}
			return err
		})
	}
	before := launch.SignIn.ClaudeCredentials
	err := probe()
	if errors.Is(err, acpSignedOut) && !bytes.Equal(before, launch.SignIn.ClaudeCredentials) && !launch.SignIn.needsClaudeRenewal() {
		return probe()
	}
	return err
}
