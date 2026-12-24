// Package settings keeps the one record of the service's settings, and answers SettingsService:
// the record and its watch, the status of the server, the update check and the restart. Stage 2,
// part 9, sprint B. Other parts read the record through Read, PublicAddress and Git.
package settings

import (
	"context"
	"errors"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/runnerpath"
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
	errPublicAddress = store.NewDomainError("The public address must be an http or https address with a host.")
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

// lockSettings reads the settings only if the owner reviewed the latest revision.
func lockSettings(ctx context.Context, tx *store.Tx, base uint64) (*lgtmv1.ServiceSettings, error) {
	var revision int64
	if err := tx.QueryRow(ctx, "SELECT revision FROM service_settings WHERE id = 1 FOR UPDATE").Scan(&revision); err != nil {
		return nil, err
	}
	if uint64(revision) != base {
		return nil, errChanged
	}
	return Read(ctx, tx)
}

// save replaces the settings when base is the stored revision, raises the revision, and records
// the change for the watch.
func save(ctx context.Context, tx *store.Tx, base uint64, next *lgtmv1.ServiceSettings) (*lgtmv1.ServiceSettings, error) {
	current, err := lockSettings(ctx, tx, base)
	if err != nil {
		return nil, err
	}
	// Only a reviewed restore can replace a checklist. Older runners omit it.
	if next.SetupChecklist != nil && !proto.Equal(next.SetupChecklist, current.SetupChecklist) {
		return nil, errInvalid
	}
	next.SetupChecklist = current.SetupChecklist
	if next.ModelDefaults != nil && !proto.Equal(next.ModelDefaults, current.ModelDefaults) {
		return nil, errInvalid
	}
	var migrated bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('model_policy_migration') IS NOT NULL").Scan(&migrated); err != nil {
		return nil, err
	}
	if migrated {
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM model_policy_migration WHERE id=1)").Scan(&migrated); err != nil {
			return nil, err
		}
	}
	firstRunChoice := migrated && !current.FirstRunDone && next.FirstRunDone && current.GitMessages == nil && next.GitMessages != nil
	if current.ModelDefaults != nil || migrated {
		if !firstRunChoice && next.GitMessages != nil && !proto.Equal(next.GitMessages, current.GitMessages) {
			return nil, errInvalid
		}
		next.ModelDefaults = proto.CloneOf(current.ModelDefaults)
		if firstRunChoice {
			next.Revision = base
			if err := firstRunModels(ctx, tx, next); err != nil {
				return nil, err
			}
		} else {
			next.GitMessages = proto.CloneOf(current.GitMessages)
		}
	}
	if next.SiteEnabled == nil {
		next.SiteEnabled = current.SiteEnabled
	}
	if next.SitePort == nil {
		next.SitePort = current.SitePort
	}
	if next.SiteCheckIntervalSeconds == nil {
		next.SiteCheckIntervalSeconds = current.SiteCheckIntervalSeconds
	}
	return saveRecord(ctx, tx, next)
}

func saveRecord(ctx context.Context, tx *store.Tx, next *lgtmv1.ServiceSettings) (*lgtmv1.ServiceSettings, error) {
	var revision int64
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
	if s.WorkspaceFolder != "" {
		s.WorkspaceFolder = path.Clean(s.WorkspaceFolder)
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
	for component := range strings.SplitSeq(folder, "/") {
		if component == ".." {
			return false
		}
	}
	return len(folder) <= maxWorkspaceBytes && utf8.ValidString(folder) && !strings.ContainsFunc(folder, unicode.IsControl) &&
		(runnerpath.Absolute(folder) || folder == "~" || strings.HasPrefix(folder, "~/"))
}

// validWord is a nonempty printable value without spaces.
func validWord(value string, limit int) bool {
	return value != "" && len(value) <= limit && utf8.ValidString(value) &&
		!strings.ContainsFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// cleanPublicAddress accepts an empty address, or an http or https address of at most 512 bytes
// with a host and no user, query or fragment. The owner decided on 2026-12-06 that plain HTTP on the
// local network is a normal way to host the product. A path is the prefix under which the owner's
// proxy serves the product, such as /lgtm; it keeps letters, digits and the characters . _ ~ -
// in each segment. It returns the address without a trailing slash.
func cleanPublicAddress(address string) (string, bool) {
	if address == "" {
		return "", true
	}
	if len(address) > maxPublicAddressBytes || strings.ContainsAny(address, "?#\\%") ||
		strings.ContainsFunc(address, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return "", false
	}
	parsed, err := url.Parse(address)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" ||
		parsed.Hostname() == "" || parsed.User != nil || parsed.Opaque != "" || strings.HasSuffix(parsed.Host, ":") {
		return "", false
	}
	if port := parsed.Port(); port != "" {
		if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
			return "", false
		}
	}
	prefix := strings.TrimSuffix(parsed.Path, "/")
	if prefix != "" {
		for _, segment := range strings.Split(prefix, "/")[1:] {
			if segment == "" || segment == "." || segment == ".." || strings.ContainsFunc(segment, func(r rune) bool {
				return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._~-", r))
			}) {
				return "", false
			}
		}
	}
	return parsed.Scheme + "://" + strings.ToLower(parsed.Host) + prefix, true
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
	if fallback == "" {
		return "", nil
	}
	_, port, _, err := websiteStatus(ctx, q, addressPort(fallback))
	if err != nil {
		return "", err
	}
	return moveLoopbackAddress(fallback, port), nil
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

// LockGitHubMode serializes changes to the service mode with changes to connected accounts.
func LockGitHubMode(ctx context.Context, tx *store.Tx) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('lgtm-github-mode'))")
	return err
}

// GitHubModes returns which kinds are connected. An App is connected after installation, and the
// person's sign-in to the shared LGTM Studio GitHub App is connected while the server holds it.
func GitHubModes(ctx context.Context, q Querier) (app, token, signIn bool, err error) {
	err = q.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM github_apps WHERE installation_id IS NOT NULL),
       EXISTS (SELECT 1 FROM github_accounts WHERE via = 'token'),
       EXISTS (SELECT 1 FROM github_accounts WHERE via = 'sign_in')`).Scan(&app, &token, &signIn)
	return
}

// EffectiveGitHubMode keeps the saved choice while connections of that kind exist. Without a
// usable saved choice, the token comes first, then the App, then the sign-in. The sign-in answers
// first for the repositories that it covers in every mode; the mode names the way that answers for
// the other repositories, and in the sign-in mode they use the machine's own credentials.
func EffectiveGitHubMode(saved lgtmv1.GithubMode, app, token, signIn bool) lgtmv1.GithubMode {
	switch {
	case signIn && saved == lgtmv1.GithubMode_GITHUB_MODE_SIGN_IN:
		return lgtmv1.GithubMode_GITHUB_MODE_SIGN_IN
	case app && (!token || saved == lgtmv1.GithubMode_GITHUB_MODE_APP):
		return lgtmv1.GithubMode_GITHUB_MODE_APP
	case token:
		return lgtmv1.GithubMode_GITHUB_MODE_TOKEN
	case signIn:
		return lgtmv1.GithubMode_GITHUB_MODE_SIGN_IN
	default:
		return lgtmv1.GithubMode_GITHUB_MODE_UNSPECIFIED
	}
}

// ReconcileGitHubMode saves an automatic switch and records it for the settings watch.
// The caller holds the mode lock across the change to connections.
func ReconcileGitHubMode(ctx context.Context, tx *store.Tx) error {
	var mounted bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('service_settings') IS NOT NULL").Scan(&mounted); err != nil || !mounted {
		return err
	}
	current, err := Read(ctx, tx)
	if err != nil {
		return err
	}
	app, token, signIn, err := GitHubModes(ctx, tx)
	if err != nil {
		return err
	}
	mode := EffectiveGitHubMode(current.GetGithubMode(), app, token, signIn)
	if mode == current.GetGithubMode() {
		return nil
	}
	current.GithubMode = mode
	_, err = saveRecord(ctx, tx, current)
	return err
}

func validateGitHubMode(ctx context.Context, tx *store.Tx, next *lgtmv1.ServiceSettings) error {
	var mounted bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('github_accounts') IS NOT NULL").Scan(&mounted); err != nil {
		return err
	}
	var app, token, signIn bool
	if mounted {
		var err error
		app, token, signIn, err = GitHubModes(ctx, tx)
		if err != nil {
			return err
		}
	}
	switch next.GetGithubMode() {
	case lgtmv1.GithubMode_GITHUB_MODE_APP:
		if !app {
			return errGitHubModeUnavailable
		}
	case lgtmv1.GithubMode_GITHUB_MODE_TOKEN:
		if !token {
			return errGitHubModeUnavailable
		}
	case lgtmv1.GithubMode_GITHUB_MODE_SIGN_IN:
		if !signIn {
			return errGitHubModeUnavailable
		}
	case lgtmv1.GithubMode_GITHUB_MODE_UNSPECIFIED:
		// Saves of other settings may omit the mode. Keep it when several kinds are connected.
		current, err := Read(ctx, tx)
		if err != nil {
			return err
		}
		next.GithubMode = EffectiveGitHubMode(current.GetGithubMode(), app, token, signIn)
	default:
		return errInvalid
	}
	return nil
}

var errGitHubModeUnavailable = store.NewDomainError("That GitHub mode has no connected account.")

// GitChoice is the identity and credential source for a repository.
type GitChoice struct {
	As            lgtmv1.GithubAs
	Mode          lgtmv1.GithubMode
	Identity      *linkv1.GitIdentity
	RemoveCredits bool
	Repository    string
	AccountKey    string
}

// GitReader reads the identity and removal of credits from the project and its repository.
type GitReader func(ctx context.Context, q Querier, projectID string) (GitChoice, error)

var githubRepositoryName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
var githubAccountName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)

// GitHubRepository reads the owner and repository from a github.com Git remote.
func GitHubRepository(remote string) (string, string) {
	var host, path string
	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil || u.RawQuery != "" || u.Fragment != "" {
			return "", ""
		}
		switch u.Scheme {
		case "https", "http", "ssh", "git":
		default:
			return "", ""
		}
		host, path = u.Hostname(), strings.TrimPrefix(u.Path, "/")
	} else {
		authority, rest, ok := strings.Cut(remote, ":")
		if !ok {
			return "", ""
		}
		host = authority
		if _, name, ok := strings.Cut(authority, "@"); ok {
			host = name
		}
		path = rest
	}
	owner, repo, ok := strings.Cut(strings.TrimSuffix(path, "/"), "/")
	repo = strings.TrimSuffix(repo, ".git")
	if !strings.EqualFold(host, "github.com") || !ok || !githubAccountName.MatchString(owner) ||
		!githubRepositoryName.MatchString(repo) || repo == "." || repo == ".." {
		return "", ""
	}
	return owner, repo
}

// Git reads the service's choice, the project's overrides and the identity of the repository.
// When a caller has the checkout's remote it can pass it directly. Otherwise the project's
// repository supplies the remote.
func Git(ctx context.Context, q Querier, projectID string, remotes ...string) (GitChoice, error) {
	s, err := Read(ctx, q)
	if err != nil {
		return GitChoice{}, err
	}
	choice := GitChoice{As: s.GetGithubAs(), Mode: s.GetGithubMode(), RemoveCredits: s.GetRemoveAgentCredits()}
	var remote string
	if projectID != "" {
		var removeCredits *bool
		var as *int16
		err := q.QueryRow(ctx, `
SELECT p.remove_credits, p.github_as, coalesce(r.remote, '')
FROM projects p LEFT JOIN repositories r ON r.id = p.repository_id
WHERE p.id = $1`, projectID).Scan(&removeCredits, &as, &remote)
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
	if len(remotes) != 0 {
		remote = remotes[0]
	}
	owner, repository := GitHubRepository(remote)
	if owner == "" {
		return choice, nil
	}
	choice.Repository = owner + "/" + repository
	if choice.Mode == lgtmv1.GithubMode_GITHUB_MODE_UNSPECIFIED {
		app, token, signIn, err := GitHubModes(ctx, q)
		if err != nil {
			return GitChoice{}, err
		}
		choice.Mode = EffectiveGitHubMode(choice.Mode, app, token, signIn)
	}
	var login string
	var id *int64
	switch choice.Mode {
	case lgtmv1.GithubMode_GITHUB_MODE_TOKEN:
		choice.As = lgtmv1.GithubAs_GITHUB_AS_OWNER
		err = q.QueryRow(ctx, `
SELECT login_key, login, user_id FROM github_accounts
WHERE via = 'token' AND NOT refused ORDER BY connected_at, login_key LIMIT 1`).Scan(&choice.AccountKey, &login, &id)
	case lgtmv1.GithubMode_GITHUB_MODE_APP:
		choice.AccountKey = strings.ToLower(owner)
		err = q.QueryRow(ctx, `
SELECT CASE WHEN $2 THEN coalesce(owner_login, '') ELSE slug || '[bot]' END,
       CASE WHEN $2 THEN owner_user_id ELSE bot_user_id END
FROM github_apps WHERE login_key = $1 AND installation_id IS NOT NULL`,
			choice.AccountKey, choice.As == lgtmv1.GithubAs_GITHUB_AS_OWNER).Scan(&login, &id)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return GitChoice{}, err
	}
	if login != "" {
		address := login + "@" + noReplyDomain
		if id != nil {
			address = strconv.FormatInt(*id, 10) + "+" + address
		}
		choice.Identity = &linkv1.GitIdentity{Name: login, Email: address}
	}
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
