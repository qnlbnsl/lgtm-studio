package actions

import (
	"net/url"
	"strings"
)

// localOwner is the owner of a repository without a GitHub remote, in GITHUB_REPOSITORY of a run.
const localOwner = "local"

// maxRepositoryName bounds the name part, as GitHub bounds a repository's name.
const maxRepositoryName = 100

// runRepository names a repository as owner/name, which a run sees as GITHUB_REPOSITORY. A
// repository with a GitHub remote has the owner and the name of that remote. Any other repository,
// such as one whose remote is a local path, is "local/" and the repository's own name, so that the
// value stays the same from run to run.
func runRepository(name, remote string) string {
	if slug := gitHubSlug(remote); slug != "" {
		return slug
	}
	return localOwner + "/" + repositoryPart(name)
}

// gitHubSlug returns owner/name of a remote on github.com over HTTPS, SSH or Git, or "".
func gitHubSlug(remote string) string {
	remote = strings.TrimSpace(remote)
	if rest, ok := strings.CutPrefix(remote, "git@github.com:"); ok {
		remote = "ssh://git@github.com/" + rest
	}
	parsed, err := url.Parse(remote)
	if err != nil || !strings.EqualFold(parsed.Hostname(), "github.com") {
		return ""
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https", "http", "ssh", "git":
	default:
		return ""
	}
	path := strings.TrimSuffix(strings.Trim(parsed.Path, "/"), ".git")
	owner, project, ok := strings.Cut(path, "/")
	if !ok || !slugPart(owner) || !slugPart(project) {
		return ""
	}
	return owner + "/" + project
}

// slugPart says whether a part of owner/name holds only the characters that GitHub allows.
func slugPart(part string) bool {
	if part == "" || part == "." || part == ".." || len(part) > maxRepositoryName {
		return false
	}
	for _, c := range part {
		if !nameCharacter(c) {
			return false
		}
	}
	return true
}

// repositoryPart turns a repository's name into a name that GitHub would allow: each other character
// becomes "-", and a name that is left empty is "repository".
func repositoryPart(name string) string {
	var out strings.Builder
	for _, c := range name {
		if out.Len() >= maxRepositoryName {
			break
		}
		if nameCharacter(c) {
			out.WriteRune(c)
		} else {
			out.WriteByte('-')
		}
	}
	part := strings.Trim(out.String(), "-")
	if part == "" || part == "." || part == ".." {
		return "repository"
	}
	return part
}

func nameCharacter(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.'
}
