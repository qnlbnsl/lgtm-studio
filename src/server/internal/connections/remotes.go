package connections

import (
	"context"
	"net/url"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// remoteKey returns the host and path of a Git link in the form that names a repository on a
// hosting service: the host in lower case with a port only when it is not the scheme's default,
// and the path in lower case without a leading slash, a trailing slash or ".git".
// The scheme and the user name do not count, because a hosting service serves the same
// repository over HTTPS and SSH, and GitHub compares owners and names without case.
func remoteKey(raw string) (string, bool) {
	var host, port, path string
	if scheme, _, network := strings.Cut(raw, "://"); network {
		u, err := url.Parse(raw)
		if err != nil || u.Opaque != "" {
			return "", false
		}
		host, port, path = u.Hostname(), u.Port(), u.Path
		if port == defaultPort(strings.ToLower(scheme)) {
			port = ""
		}
	} else {
		// The shorthand of SSH: [user@]host:path.
		authority, rest, ok := strings.Cut(raw, ":")
		if !ok || strings.Contains(authority, "/") {
			return "", false
		}
		if _, after, found := strings.Cut(authority, "@"); found {
			authority = after
		}
		host, path = authority, rest
	}
	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	if host == "" || path == "" {
		return "", false
	}
	key := strings.ToLower(host)
	if port != "" {
		key += ":" + port
	}
	return key + "/" + strings.ToLower(path), true
}

func defaultPort(scheme string) string {
	switch scheme {
	case "http":
		return "80"
	case "https":
		return "443"
	case "ssh":
		return "22"
	case "git":
		return "9418"
	}
	return ""
}

// storedRemotes maps the remote key of every stored repository to its identifier. When two
// repositories share a key, the one with the lower identifier is kept. A removed repository is not
// stored any more, so its link can be added again.
func storedRemotes(ctx context.Context, s *store.Store) (map[string]string, error) {
	found := map[string]string{}
	err := s.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `SELECT id, remote FROM repositories WHERE remote IS NOT NULL AND NOT removed ORDER BY id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, remote string
			if err := rows.Scan(&id, &remote); err != nil {
				return err
			}
			if key, ok := remoteKey(remote); ok {
				if _, taken := found[key]; !taken {
					found[key] = id
				}
			}
		}
		return rows.Err()
	})
	return found, err
}

// storedRepository returns the stored repository whose remote equals either link of r.
func storedRepository(remotes map[string]string, r gitHubRepo) (string, bool) {
	for _, link := range []string{r.SSHURL, r.CloneURL} {
		if key, ok := remoteKey(link); ok {
			if id, found := remotes[key]; found {
				return id, true
			}
		}
	}
	return "", false
}
