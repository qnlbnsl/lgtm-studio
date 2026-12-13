package config

import (
	"errors"
	"net"
	"net/url"
	"path/filepath"
	"strings"
)

const (
	Local     = "local"
	Dedicated = "dedicated"
)

var (
	ErrProfile      = errors.New("LGTM_SERVER_PROFILE must be local or dedicated.")
	ErrMixedProfile = errors.New("Local storage cannot use PostgreSQL, OpenBao or private stack settings.")
	ErrStopOnEOF    = errors.New("LGTM_STOP_ON_STDIN_EOF must be true or false.")
)

// ValidateProfile also covers settings supplied directly to app.Start, before it opens a store.
func (c Config) ValidateProfile() error {
	switch c.Profile {
	case "", Dedicated:
		return nil
	case Local:
	default:
		return ErrProfile
	}
	if c.Postgres != nil || c.OpenBaoAddr != "" || c.OpenBaoCredentialFile != "" ||
		c.AllowPrivateStack || c.PrivateStackInvalid || c.WebsiteAdminDigest != "" {
		return ErrMixedProfile
	}
	if !filepath.IsAbs(c.DataFolder) || strings.ContainsRune(c.DataFolder, 0) {
		return errors.New("Local storage requires an absolute private LGTM_DATA_FOLDER.")
	}
	host, _, err := net.SplitHostPort(c.ListenAddr)
	if err != nil || !isLoopback(host) || c.WebsiteAddress != "" && !localHost(c.WebsiteAddress) {
		return errors.New("The local server and website must listen on loopback.")
	}
	for _, origin := range append([]string{c.PublicURL}, c.AllowedOrigins...) {
		u, err := url.Parse(origin)
		if err != nil || !localHost(u.Hostname()) || u.User != nil {
			return errors.New("Local website origins must use loopback.")
		}
	}
	return nil
}

func localHost(host string) bool {
	return strings.EqualFold(host, "localhost") || isLoopback(host)
}
