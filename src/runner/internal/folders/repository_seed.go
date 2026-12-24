package folders

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// A creation only writes regular top-level files. Never allow Git metadata,
// attributes, control files or a directory supplied by a client.
func validSeed(cmd *linkv1.MakeRepository, safe func(string) bool) bool {
	seed := cmd.Seed
	if seed == nil {
		return true
	}
	if len(seed.Files) > 24 || len(seed.Files) > 0 && strings.TrimSpace(seed.Files[".gitignore"]) == "" {
		return false
	}
	total := 0
	names := map[string]bool{}
	for name, content := range seed.Files {
		key := strings.ToLower(name)
		if !validRepositoryName(name) || names[key] || strings.HasPrefix(name, "-") || strings.HasPrefix(name, ".") && name != ".gitignore" || !safe(name) || !safe(content) {
			return false
		}
		names[key] = true
		total += len(content)
	}
	if total > 32768 || seed.Publish && (len(seed.Files) == 0 || seed.Origin == "" || seed.CommitTime <= 0) {
		return false
	}
	if seed.Origin != "" {
		slug, ok := gitHubRepository(seed.Origin)
		if !ok || seed.Origin != "https://github.com/"+slug+".git" || !strings.HasSuffix(slug, "/"+cmd.Name) || !safe(seed.Origin) {
			return false
		}
	}
	return true
}

func writeSeedFile(dir *os.File, name, data string) error {
	f, err := createSeedFile(dir, name)
	if err != nil {
		return err
	}
	_, err = f.WriteString(data)
	return errors.Join(err, f.Sync(), f.Close())
}

func seedDirectory(ctx context.Context, parent *os.File, name string) (*os.File, error) {
	fd, err := openContainedDirectory(ctx, int(parent.Fd()), name)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func seedText(ctx context.Context, dir *os.File, name string) (string, error) {
	file, err := openRegularAt(int(dir.Fd()), name, noFollow)
	if err != nil {
		return "", err
	}
	data, _, err := readOpenedFile(ctx, file, 65536)
	return string(data), err
}

// The note stays inside .git. Binding it to the directory identity prevents
// treating a copied repository as a completed attempt.
func seedNote(ctx context.Context, dir, metadata *os.File, operation string) (string, error) {
	identity, err := directoryIdentity(dir)
	if err != nil {
		return "", err
	}
	config, err := seedText(ctx, metadata, "config")
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s %d %d %x", operation, identity.Device, identity.Inode, sha256.Sum256([]byte(config))), nil
}

func verifySeed(ctx context.Context, root *os.File, cmd *linkv1.MakeRepository) (string, bool) {
	dir, err := seedDirectory(ctx, root, cmd.Name)
	if err != nil {
		return "", false
	}
	defer dir.Close()
	entries, err := dir.Readdirnames(-1)
	if err != nil || len(entries) != len(cmd.Seed.Files)+1 {
		return "", false
	}
	for name, data := range cmd.Seed.Files {
		if got, err := seedText(ctx, dir, name); err != nil || got != data {
			return "", false
		}
	}
	meta, err := seedDirectory(ctx, dir, ".git")
	if err != nil {
		return "", false
	}
	defer meta.Close()
	note, err := seedNote(ctx, dir, meta, cmd.OperationId)
	if err != nil {
		return "", false
	}
	head, err := seedText(ctx, meta, "HEAD")
	if err != nil || head != "ref: refs/heads/main\n" {
		return "", false
	}
	refs, err := seedDirectory(ctx, meta, "refs")
	if err != nil {
		return "", false
	}
	defer refs.Close()
	heads, err := seedDirectory(ctx, refs, "heads")
	if err != nil {
		return "", false
	}
	defer heads.Close()
	commit, err := seedText(ctx, heads, "main")
	if cmd.Seed.Publish {
		if err != nil {
			return "", false
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", false
	}
	commit = strings.TrimSpace(commit)
	got, err := seedText(ctx, meta, "studio-creation")
	return commit, err == nil && got == note+" "+commit && repositoryEntryMatches(int(root.Fd()), cmd.Name, dir)
}

// Hosted starts prepare Git metadata in a private scratch repository. Even
// on retry, Git can only publish the reviewed bytes, never later local edits,
// a replaced checkout, its credentials, its configuration or its hooks.
type seedSnapshot struct{ path, git, commit string }

func (s *seedSnapshot) prepare(ctx context.Context, seed *linkv1.RepositorySeed, opts RepositoryOptions) error {
	path, err := privateSnapshot(os.TempDir())
	if err != nil {
		return err
	}
	s.path = path
	s.git = installedFolderGit(checkoutPaths{root: path, gitDir: path, commonDir: path})
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	for name, data := range seed.Files {
		if err := writeSeedFile(dir, name, data); err != nil {
			return err
		}
	}
	if err := opts.InitGit(ctx, dir); err != nil {
		return err
	}
	run := func(args ...string) (string, error) {
		out, code, err := runRepositoryGit(ctx, s.git, path, false, nil, args...)
		if err != nil || code != 0 {
			return "", errFolderUnreadable
		}
		return strings.TrimSpace(out), nil
	}
	if _, err := run("remote", "add", "origin", seed.Origin); err != nil {
		return err
	}
	if !seed.Publish {
		return nil
	}
	if _, err := run("add", "--force", "--", "."); err != nil {
		return err
	}
	// Both timestamps are frozen in the operation so a lost acknowledgement
	// can only retry the identical commit.
	date := fmt.Sprintf("@%d +0000", seed.CommitTime)
	stamp := func(c *exec.Cmd) (func(), error) {
		c.Env = append(c.Env, "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
		return func() {}, nil
	}
	_, code, err := runRepositoryGitWith(ctx, s.git, path, false, nil, stamp, "-c", "user.name=LGTM Studio", "-c", "user.email=studio@example.invalid", "commit", "--quiet", "-m", "Add the reviewed starter files")
	if err != nil || code != 0 {
		return errFolderUnreadable
	}
	s.commit, err = run("rev-parse", "HEAD")
	return err
}

func (s *seedSnapshot) publish(ctx context.Context, seed *linkv1.RepositorySeed, opts RepositoryOptions) bool {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	source, lend, ok := cloneSource(ctx, seed.Origin, opts.Credentials)
	if !ok || lend == nil {
		return false
	}
	authorize := func(c *exec.Cmd) (func(), error) {
		c.Env = append(c.Env, "GIT_ALLOW_PROTOCOL=https:http")
		return lend(c)
	}
	_, code, err := runRepositoryGitWith(ctx, s.git, s.path, false, nil, authorize,
		"-c", "http.followRedirects=false", "push", "--force-with-lease=refs/heads/main:", "--", source, s.commit+":refs/heads/main")
	return err == nil && code == 0
}

// An abrupt stop can skip the staging directory's deferred cleanup. A retry
// only retires the same private directory under the already opened parent.
type seedStage struct {
	Name     string
	Identity FileIdentity
}

func rememberSeedStage(note, name string, stage *os.File) error {
	id, err := directoryIdentity(stage)
	if err != nil {
		return err
	}
	data, err := json.Marshal(seedStage{Name: name, Identity: id})
	if err != nil {
		return err
	}
	return writeCloneNote(note, string(data))
}

func recoverSeedStage(parent int, note string) error {
	data, err := os.ReadFile(note)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var saved seedStage
	if json.Unmarshal(data, &saved) != nil || filepath.Base(saved.Name) != saved.Name ||
		!strings.ContainsAny(saved.Name, "~@+=,%") || validRepositoryName(saved.Name) {
		return errFolderUnreadable
	}
	stage, err := openCloneStage(parent, saved.Name)
	if errors.Is(err, os.ErrNotExist) {
		return os.Remove(note)
	}
	if err != nil {
		return err
	}
	defer stage.Close()
	id, err := directoryIdentity(stage)
	if err != nil || id != saved.Identity || !repositoryEntryMatches(parent, saved.Name, stage) ||
		!retireRepositoryStage(parent, saved.Name, stage) {
		return errFolderUnreadable
	}
	return os.Remove(note)
}
