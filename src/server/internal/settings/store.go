// Package settings keeps the one record of the service's settings, and answers SettingsService:
// the record and its watch, the status of the server, the update check and the restart. Stage 2,
// part 9, sprint B. Other parts read the record through Read, PublicAddress and Git.
package settings

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	// topic and recordKey name the record in the change feed. The service has one record.
	topic     = "service_settings"
	recordKey = "settings"

	maxPublicAddressBytes = 512
	maxWorkspaceBytes     = 4096
	maxHarnessBytes       = 64
	maxModelBytes         = 256
	maxEffortBytes        = 64
	// noReplyDomain is GitHub's domain of no-reply addresses. A commit with <login>@ this domain is
	// counted as the account's.
	noReplyDomain = "users.noreply.github.com"
)

var (
	errChanged       = store.NewDomainError("The settings changed since you opened them.")
	errInvalid       = store.NewDomainError("The settings are not valid.")
	errPublicAddress = store.NewDomainError("The public address must be an https address with a host and no path.")
)

// Querier reads within a read or a write transaction.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Defaults returns the settings of a new server: pushes as the bot, no removal of credits, and the
// mock's values of the stall watch.
func Defaults() *lgtmv1.ServiceSettings {
	return &lgtmv1.ServiceSettings{Revision: 1, GithubAs: lgtmv1.GithubAs_GITHUB_AS_BOT, Stall: defaultStall()}
}

// defaultStall holds the mock's values of Settings → Stall watch: assigned work 5 minutes, a
// worker 10, a lead 20, one wake first, replacement after 3 stalls, a wait of 5 minutes after a
// usage limit with 12 tries, 1 restart after a crash, and an idle team closed after 60 minutes.
func defaultStall() *lgtmv1.StallWatch {
	return &lgtmv1.StallWatch{
		On: true, WorkerMinutes: 10, LeadMinutes: 20, AssignedMinutes: 5, WakeOnce: true, ReplaceAfter: 3,
		UsageWaitMinutes: 5, UsageTries: 12, CrashRestarts: 1, TeamIdleMinutes: 60,
	}
}

// normalize fills what a stored record leaves out: the stall watch, and the bot for an
// unspecified account.
func normalize(s *lgtmv1.ServiceSettings) *lgtmv1.ServiceSettings {
	if s.Stall == nil {
		s.Stall = defaultStall()
	}
	if s.GithubAs == lgtmv1.GithubAs_GITHUB_AS_UNSPECIFIED {
		s.GithubAs = lgtmv1.GithubAs_GITHUB_AS_BOT
	}
	return s
}

// Read returns the settings with their revision.
func Read(ctx context.Context, q Querier) (*lgtmv1.ServiceSettings, error) {
	var revision int64
	var data []byte
	err := q.QueryRow(ctx, "SELECT revision, settings FROM service_settings WHERE id = 1").Scan(&revision, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return Defaults(), nil
	}
	if err != nil {
		return nil, err
	}
	var s lgtmv1.ServiceSettings
	if err := proto.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	s.Revision = uint64(revision)
	return normalize(&s), nil
}

// save replaces the settings when base is the stored revision, raises the revision, and records
// the change for the watch.
func save(ctx context.Context, tx *store.Tx, base uint64, next *lgtmv1.ServiceSettings) (*lgtmv1.ServiceSettings, error) {
	var revision int64
	if err := tx.QueryRow(ctx, "SELECT revision FROM service_settings WHERE id = 1 FOR UPDATE").Scan(&revision); err != nil {
		return nil, err
	}
	if uint64(revision) != base {
		return nil, errChanged
	}
	stored := proto.CloneOf(next)
	stored.Revision = 0
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(stored)
	if err != nil {
		return nil, err
	}
	if data == nil {
		data = []byte{}
	}
	if err := tx.QueryRow(ctx, `
UPDATE service_settings SET revision = revision + 1, settings = $1 WHERE id = 1 RETURNING revision`, data).Scan(&revision); err != nil {
		return nil, err
	}
	if err := tx.Record(store.ChangeRef{Topic: topic, Key: recordKey, Change: store.Saved}); err != nil {
		return nil, err
	}
	saved := proto.CloneOf(stored)
	saved.Revision = uint64(revision)
	return normalize(saved), nil
}

// check validates the owner's settings and returns them cleaned: the public address as an origin.
func check(s *lgtmv1.ServiceSettings) (*lgtmv1.ServiceSettings, error) {
	if s == nil {
		return nil, errInvalid
	}
	s = proto.CloneOf(s)
	address, ok := cleanPublicAddress(s.GetPublicAddress())
	if !ok {
		return nil, errPublicAddress
	}
	s.PublicAddress = address
	if _, known := lgtmv1.GithubAs_name[int32(s.GetGithubAs())]; !known {
		return nil, errInvalid
	}
	if m := s.GitMessages; m != nil && (!validWord(m.GetHarness(), maxHarnessBytes) ||
		!validWord(m.GetModelId(), maxModelBytes) || m.EffortId != nil && !validWord(m.GetEffortId(), maxEffortBytes)) {
		return nil, errInvalid
	}
	if !validStall(s.GetStall()) || !validWorkspace(s.GetWorkspaceFolder()) {
		return nil, errInvalid
	}
	return normalize(s), nil
}

// validStall checks the stall watch of sprint D. An absent one takes the defaults.
func validStall(w *lgtmv1.StallWatch) bool {
	if w == nil {
		return true
	}
	inside := func(v, low, high uint32) bool { return low <= v && v <= high }
	const day = 1440
	return inside(w.GetWorkerMinutes(), 1, day) && inside(w.GetLeadMinutes(), 1, day) &&
		inside(w.GetAssignedMinutes(), 1, day) && inside(w.GetReplaceAfter(), 1, 9) &&
		inside(w.GetUsageWaitMinutes(), 1, day) && inside(w.GetUsageTries(), 1, 99) &&
		inside(w.GetCrashRestarts(), 0, 9) && inside(w.GetTeamIdleMinutes(), 5, day)
}

// validWorkspace accepts no folder, an absolute folder, or a folder under the home folder.
func validWorkspace(folder string) bool {
	if folder == "" {
		return true
	}
	return len(folder) <= maxWorkspaceBytes && utf8.ValidString(folder) && !strings.ContainsFunc(folder, unicode.IsControl) &&
		(strings.HasPrefix(folder, "/") || folder == "~" || strings.HasPrefix(folder, "~/"))
}

// validWord is a nonempty printable value without spaces.
func validWord(value string, limit int) bool {
	return value != "" && len(value) <= limit && utf8.ValidString(value) &&
		!strings.ContainsFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// cleanPublicAddress accepts an empty address, or an https address of at most 512 bytes with a host
// and no path, user, query or fragment. It returns the address as an origin.
func cleanPublicAddress(address string) (string, bool) {
	if address == "" {
		return "", true
	}
	if len(address) > maxPublicAddressBytes || strings.ContainsAny(address, "?#\\") ||
		strings.ContainsFunc(address, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return "", false
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.Hostname() == "" || parsed.User != nil ||
		parsed.Opaque != "" || (parsed.Path != "" && parsed.Path != "/") || strings.HasSuffix(parsed.Host, ":") {
		return "", false
	}
	if port := parsed.Port(); port != "" {
		if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
			return "", false
		}
	}
	return "https://" + strings.ToLower(parsed.Host), true
}

// PublicAddress returns the owner's public address, or fallback, LGTM_PUBLIC_URL, when it is empty.
func PublicAddress(ctx context.Context, q Querier, fallback string) (string, error) {
	s, err := Read(ctx, q)
	if err != nil {
		return "", err
	}
	if s.GetPublicAddress() != "" {
		return s.GetPublicAddress(), nil
	}
	return fallback, nil
}

// NeedToKnow returns whether a new team starts with need-to-know on, which the Board reads.
// Sprint I.
func NeedToKnow(ctx context.Context, q Querier) (bool, error) {
	s, err := Read(ctx, q)
	if err != nil {
		return false, err
	}
	return s.GetNeedToKnow(), nil
}

// GitChoice is the account that pushes for a project, and whether its merges leave out the
// credits of agents.
type GitChoice struct {
	// As is "the bot" or "me", after the project's override.
	As lgtmv1.GithubAs
	// Identity is the account's name and no-reply address, or nil when no account is connected:
	// then the checkout's own Git identity stays.
	Identity *linkv1.GitIdentity
	// RemoveCredits is true when merges and starts leave out the credits of agents.
	RemoveCredits bool
}

// GitReader reads the account and the removal of credits for a project. Git is one. The app
// installs it in the parts that start agents and send merges, so that a part's own tests need no
// table of settings.
type GitReader func(ctx context.Context, q Querier, projectID string) (GitChoice, error)

// Git returns the account and the removal of credits for a project: the project's overrides over
// the service's settings. An empty project, or a project that the server does not hold, takes the
// service's settings. "Me" is the owner's first connected GitHub account that GitHub has not
// refused. "The bot" is a GitHub App of the owner's server, which this server cannot create yet,
// so it has no identity.
func Git(ctx context.Context, q Querier, projectID string) (GitChoice, error) {
	s, err := Read(ctx, q)
	if err != nil {
		return GitChoice{}, err
	}
	choice := GitChoice{As: s.GetGithubAs(), RemoveCredits: s.GetRemoveAgentCredits()}
	if projectID != "" {
		var removeCredits *bool
		var as *int16
		err := q.QueryRow(ctx, "SELECT remove_credits, github_as FROM projects WHERE id = $1", projectID).Scan(&removeCredits, &as)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return GitChoice{}, err
		}
		if removeCredits != nil {
			choice.RemoveCredits = *removeCredits
		}
		if as != nil && *as != int16(lgtmv1.GithubAs_GITHUB_AS_UNSPECIFIED) {
			choice.As = lgtmv1.GithubAs(*as)
		}
	}
	if choice.As != lgtmv1.GithubAs_GITHUB_AS_OWNER {
		return choice, nil
	}
	var login string
	err = q.QueryRow(ctx, `
SELECT login FROM github_accounts WHERE NOT refused ORDER BY connected_at, login_key LIMIT 1`).Scan(&login)
	if errors.Is(err, pgx.ErrNoRows) {
		return choice, nil
	}
	if err != nil {
		return GitChoice{}, err
	}
	choice.Identity = &linkv1.GitIdentity{Name: login, Email: login + "@" + noReplyDomain}
	return choice, nil
}

// GitMessages returns the model for Git messages, or nil when none is chosen.
func GitMessages(ctx context.Context, q Querier) (*lgtmv1.GitMessagesModel, error) {
	s, err := Read(ctx, q)
	if err != nil {
		return nil, err
	}
	return s.GetGitMessages(), nil
}
