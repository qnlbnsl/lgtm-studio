package config

import (
	"errors"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"unicode"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The shapes of a GitHub App's client identifier and slug, as the Connections part checks them.
var (
	gitHubClientID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	gitHubSlug     = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,98}[a-z0-9])?$`)
)

// Config is the server's settings.
type Config struct {
	// Profile selects the storage pair. The zero value preserves dedicated deployments.
	Profile               string
	StopOnStdinEOF        bool
	ListenAddr            string
	PublicURL             string
	AllowedOrigins        []string
	WebsiteAdminDigest    string
	WebsiteAddress        string
	WebsiteHTTPSPort      uint32
	Password              string
	Postgres              *pgxpool.Config
	AllowPrivateStack     bool
	OpenBaoAddr           string
	OpenBaoCredentialFile string
	// WorkflowsFolder names the folder of workflow files whose build-loop.json replaces the shipped
	// workflow for the whole server, and whose repositories/<repository identifier>.json replaces it
	// for the projects of one repository. Empty means that every project uses the shipped workflow.
	WorkflowsFolder string
	// ReleaseURL names the address that answers the newest release of LGTM Studio for the update
	// check, an https address or a loopback http address. Empty means that the check has no source.
	// Stage 2, part 9, sprint B.
	ReleaseURL string
	// DataFolder names the server's data folder, which Settings → About shows. Empty means that
	// About shows none.
	DataFolder string
	// ClientDownloads names the folder of the client installer and the client programs that the
	// server hands out under /install/, which the server's image fills. Empty means that the server
	// hands out none, and the website shows a build from a checkout (issue 1661).
	ClientDownloads string
	// DisplayPorts are the ports on which the server serves frames, one open frame on each port:
	// pages of agents and running products, which never share the website's origin. LGTM_DISPLAY_PORTS
	// names a range such as 8790-8809, the default, or one port, and holds at most 20 ports. An empty
	// value turns frames off. Stage 2, part 9, sprint G.
	DisplayPorts []int
	// PlainDisplayPorts are the ports on which the stack's web server passes plain HTTP to the
	// display ports, in their order, for a page over plain HTTP on the local network.
	// LGTM_DISPLAY_PLAIN_PORTS names a range that holds at least as many ports as LGTM_DISPLAY_PORTS.
	// Empty means that a plain frame is reached at its display port itself.
	PlainDisplayPorts []int
	// GitHubAppClientID and GitHubAppSlug name the GitHub App of the person's device sign-in, from
	// LGTM_GITHUB_APP_CLIENT_ID and LGTM_GITHUB_APP_SLUG. Empty means the shared LGTM Studio App, as
	// the owner decided on 2026-12-07. A self-hosted server that registered its own App sets both.
	GitHubAppClientID string
	GitHubAppSlug     string
	// PrivateStackInvalid records that LGTM_ALLOW_PRIVATE_STACK is neither true nor false, so the
	// application names that setting and not the PostgreSQL settings.
	PrivateStackInvalid bool
}

// Load reads the settings and builds the database configuration. It leaves the
// website and vault settings for the application to validate after reconciliation.
func Load(lookup func(string) (string, bool)) (Config, error) {
	value := func(name string) string {
		v, _ := lookup(name)
		return v
	}
	withDefault := func(name, fallback string) string {
		if v, ok := lookup(name); ok {
			return v
		}
		return fallback
	}

	cfg := Config{
		Profile:               withDefault("LGTM_SERVER_PROFILE", Dedicated),
		ListenAddr:            withDefault("LGTM_LISTEN_ADDR", "127.0.0.1:8080"),
		PublicURL:             value("LGTM_PUBLIC_URL"),
		WebsiteAdminDigest:    value("LGTM_WEBSITE_ADMIN_DIGEST"),
		WebsiteAddress:        value("LGTM_WEB_ADDRESS"),
		Password:              value("LGTM_WEB_PASSWORD"),
		OpenBaoAddr:           value("LGTM_OPENBAO_ADDR"),
		OpenBaoCredentialFile: value("LGTM_OPENBAO_CREDENTIAL_FILE"),
		WorkflowsFolder:       value("LGTM_WORKFLOWS_FOLDER"),
		ReleaseURL:            value("LGTM_RELEASE_URL"),
		DataFolder:            value("LGTM_DATA_FOLDER"),
		ClientDownloads:       value("LGTM_CLIENT_DOWNLOADS"),
		GitHubAppClientID:     value("LGTM_GITHUB_APP_CLIENT_ID"),
		GitHubAppSlug:         value("LGTM_GITHUB_APP_SLUG"),
	}
	switch cfg.Profile {
	case Local, Dedicated:
	default:
		return cfg, ErrProfile
	}
	switch withDefault("LGTM_STOP_ON_STDIN_EOF", "false") {
	case "true":
		cfg.StopOnStdinEOF = true
	case "false":
	default:
		return cfg, ErrStopOnEOF
	}
	if cfg.WebsiteAddress == "" {
		if host, _, err := net.SplitHostPort(cfg.ListenAddr); err == nil {
			cfg.WebsiteAddress = host
			if host == "" {
				cfg.WebsiteAddress = "0.0.0.0"
			}
		}
	}
	ports, err := displayPorts("LGTM_DISPLAY_PORTS", withDefault("LGTM_DISPLAY_PORTS", defaultDisplayPorts))
	if err != nil {
		return cfg, err
	}
	cfg.DisplayPorts = ports
	plain, err := displayPorts("LGTM_DISPLAY_PLAIN_PORTS", value("LGTM_DISPLAY_PLAIN_PORTS"))
	if err != nil {
		return cfg, err
	}
	if len(plain) > 0 && len(plain) < len(ports) {
		return cfg, errors.New("LGTM_DISPLAY_PLAIN_PORTS must hold at least as many ports as LGTM_DISPLAY_PORTS")
	}
	cfg.PlainDisplayPorts = plain
	if websiteHTTPS := value("LGTM_WEBSITE_HTTPS_PORT"); websiteHTTPS != "" {
		port, err := strconv.ParseUint(websiteHTTPS, 10, 16)
		if err != nil || port == 0 {
			return cfg, errors.New("LGTM_WEBSITE_HTTPS_PORT is not a port")
		}
		cfg.WebsiteHTTPSPort = uint32(port)
	}
	if cfg.ReleaseURL != "" && !validReleaseURL(cfg.ReleaseURL) {
		return cfg, errors.New("LGTM_RELEASE_URL must be an https address or a loopback http address")
	}
	if cfg.DataFolder != "" && (!filepath.IsAbs(cfg.DataFolder) || strings.ContainsRune(cfg.DataFolder, 0)) {
		return cfg, errors.New("LGTM_DATA_FOLDER must be an absolute path")
	}
	if cfg.ClientDownloads != "" && (!filepath.IsAbs(cfg.ClientDownloads) || strings.ContainsRune(cfg.ClientDownloads, 0)) {
		return cfg, errors.New("LGTM_CLIENT_DOWNLOADS must be an absolute path")
	}
	if cfg.WorkflowsFolder != "" && (!filepath.IsAbs(cfg.WorkflowsFolder) || strings.ContainsRune(cfg.WorkflowsFolder, 0)) {
		return cfg, errors.New("LGTM_WORKFLOWS_FOLDER must be an absolute path")
	}
	if cfg.GitHubAppClientID != "" && !gitHubClientID.MatchString(cfg.GitHubAppClientID) {
		return cfg, errors.New("LGTM_GITHUB_APP_CLIENT_ID must be the client identifier of a GitHub App")
	}
	if cfg.GitHubAppSlug != "" && !gitHubSlug.MatchString(cfg.GitHubAppSlug) {
		return cfg, errors.New("LGTM_GITHUB_APP_SLUG must be the slug of a GitHub App")
	}
	if cfg.PublicURL == "" {
		host, port, err := net.SplitHostPort(cfg.ListenAddr)
		if err == nil && (strings.EqualFold(host, "localhost") || isLoopback(host)) {
			cfg.PublicURL = "http://" + net.JoinHostPort(host, port)
		}
	}
	if raw := value("LGTM_ALLOWED_ORIGINS"); raw != "" {
		cfg.AllowedOrigins = strings.Split(raw, ",")
		for i, origin := range cfg.AllowedOrigins {
			cfg.AllowedOrigins[i] = strings.TrimSpace(origin)
		}
	}

	switch withDefault("LGTM_ALLOW_PRIVATE_STACK", "false") {
	case "true":
		cfg.AllowPrivateStack = true
	case "false":
	default:
		cfg.PrivateStackInvalid = true
		return cfg, errors.New("LGTM_ALLOW_PRIVATE_STACK must be true or false")
	}

	if cfg.Profile == Local {
		for _, name := range []string{"LGTM_POSTGRES_HOST", "LGTM_POSTGRES_PORT", "LGTM_POSTGRES_DATABASE", "LGTM_POSTGRES_USER", "LGTM_POSTGRES_PASSWORD_FILE"} {
			if value(name) != "" {
				return cfg, ErrMixedProfile
			}
		}
		return cfg, cfg.ValidateProfile()
	}

	host := withDefault("LGTM_POSTGRES_HOST", "127.0.0.1")
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		if addr, err := netip.ParseAddr(host[1 : len(host)-1]); err == nil && addr.Is6() {
			host = addr.String()
		}
	}
	port, err := strconv.ParseUint(withDefault("LGTM_POSTGRES_PORT", "5432"), 10, 16)
	if err != nil || port == 0 {
		return cfg, errors.New("LGTM_POSTGRES_PORT must be a port from 1 to 65535")
	}
	network, _ := pgconn.NetworkAddress(host, uint16(port))
	if host == "" || strings.ContainsAny(host, ",\x00") ||
		(network == "tcp" && !validTCPHost(host)) {
		return cfg, errors.New("LGTM_POSTGRES_HOST must name one host or socket directory")
	}
	database := withDefault("LGTM_POSTGRES_DATABASE", "lgtm_app")
	if database == "" || strings.ContainsRune(database, 0) {
		return cfg, errors.New("LGTM_POSTGRES_DATABASE must name a database")
	}
	user := withDefault("LGTM_POSTGRES_USER", "lgtm_app")
	if user == "" || strings.ContainsRune(user, 0) {
		return cfg, errors.New("LGTM_POSTGRES_USER must name a user")
	}

	password, err := readPostgresPassword(value("LGTM_POSTGRES_PASSWORD_FILE"), cfg.AllowPrivateStack)
	if err != nil {
		return cfg, err
	}

	sslMode := "verify-full"
	if isLoopback(host) || network == "unix" || (cfg.AllowPrivateStack && host == "postgres") {
		sslMode = "disable"
	}
	cfg.Postgres, err = postgresPool(host, uint16(port), database, user, password, sslMode)
	return cfg, err
}

// defaultDisplayPorts is the range of display ports of the design of part 9.
const defaultDisplayPorts = "8790-8809"

// maxDisplayPorts is the most frames that are open at once.
const maxDisplayPorts = 20

// displayPorts reads the setting name, a range of ports such as 8790-8809, or one port. An empty
// value has no ports.
func displayPorts(name, raw string) ([]int, error) {
	invalid := errors.New(name + " must be a range of at most 20 ports, such as 8790-8809")
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	first, last, isRange := strings.Cut(raw, "-")
	if !isRange {
		last = first
	}
	low, err := strconv.ParseUint(strings.TrimSpace(first), 10, 16)
	if err != nil || low == 0 {
		return nil, invalid
	}
	high, err := strconv.ParseUint(strings.TrimSpace(last), 10, 16)
	if err != nil || high < low || high-low >= maxDisplayPorts {
		return nil, invalid
	}
	ports := make([]int, 0, high-low+1)
	for port := low; port <= high; port++ {
		ports = append(ports, int(port))
	}
	return ports, nil
}

// validReleaseURL accepts an https address with a host, or an http address of a loopback host,
// without a user.
func validReleaseURL(address string) bool {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Host == "" || parsed.User != nil || strings.ContainsFunc(address, unicode.IsSpace) {
		return false
	}
	switch parsed.Scheme {
	case "https":
		return true
	case "http":
		return strings.EqualFold(parsed.Hostname(), "localhost") || isLoopback(parsed.Hostname())
	}
	return false
}

func isLoopback(host string) bool {
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Unmap().IsLoopback()
}

func validTCPHost(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	return !strings.ContainsAny(host, " \t\r\n\v\f/\\:@[]")
}

// maxPasswordFileBytes bounds the standalone password file: one line of a password.
const maxPasswordFileBytes = 4096

func readPostgresPassword(path string, privateStack bool) (string, error) {
	invalidFile := errors.New("LGTM_POSTGRES_PASSWORD_FILE must point to a protected regular password file")
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", invalidFile
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o027 != 0 {
		return "", invalidFile
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || (stat.Uid != uint32(os.Geteuid()) && stat.Gid != uint32(os.Getegid())) {
		return "", invalidFile
	}
	// A password line is short, so a longer file is refused without reading it whole.
	limit := int64(maxPasswordFileBytes)
	if privateStack {
		limit = 65
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	defer clear(data)
	if err != nil {
		return "", invalidFile
	}
	if int64(len(data)) > limit && !privateStack {
		return "", errors.New("LGTM_POSTGRES_PASSWORD_FILE must contain one nonempty password line")
	}
	line := string(data)
	password := strings.TrimSuffix(line, "\n")
	if privateStack {
		if len(line) != 65 || len(password) != 64 || strings.IndexFunc(password, func(r rune) bool {
			return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f')
		}) >= 0 {
			return "", errors.New("LGTM_POSTGRES_PASSWORD_FILE must contain 64 lowercase hexadecimal characters and a line feed")
		}
	} else {
		if len(password) != len(line) {
			password = strings.TrimSuffix(password, "\r")
		}
		if password == "" || strings.ContainsAny(password, "\r\n\x00") {
			return "", errors.New("LGTM_POSTGRES_PASSWORD_FILE must contain one nonempty password line")
		}
	}
	return password, nil
}

func postgresPool(host string, port uint16, database, user, password, sslMode string) (*pgxpool.Config, error) {
	// The driver reads its process environment as well as the explicit settings.
	// A service file can supply additional driver settings, and two variables change the session's
	// defaults. Other driver variables either lose to the explicit settings or only label the session.
	for _, name := range []string{"PGSERVICE", "PGOPTIONS", "PGTZ"} {
		if os.Getenv(name) != "" {
			return nil, errors.New(name + " cannot be used with the LGTM_POSTGRES settings")
		}
	}
	escape := strings.NewReplacer(`\`, `\\`, `'`, `\'`)
	dsn := "host='" + escape.Replace(host) + "' port=" + strconv.Itoa(int(port)) +
		" dbname='" + escape.Replace(database) + "' user='" + escape.Replace(user) +
		"' password='" + escape.Replace(password) + "' sslmode=" + sslMode + " pool_max_conns=8"
	cfg, err := pgxpool.ParseConfig(dsn)
	invalidConfig := errors.New("the LGTM_POSTGRES settings do not select one database endpoint with the required transport")
	if err != nil {
		return nil, invalidConfig
	}
	conn := cfg.ConnConfig
	if conn.Host != host || conn.Port != port || len(conn.Fallbacks) != 0 {
		return nil, invalidConfig
	}
	tls := conn.TLSConfig
	if sslMode == "verify-full" {
		if tls == nil || tls.InsecureSkipVerify || tls.ServerName != host {
			return nil, invalidConfig
		}
	} else if tls != nil {
		return nil, invalidConfig
	}
	return cfg, nil
}
