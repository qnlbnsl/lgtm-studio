package runner

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// adapterLaunch is what the guard executes and verifies.
// Args excludes the program. Members maps absolute paths to their SHA-256 digests.
// Identities maps a member path to the file that the cache verified, so the guard
// refuses a replacement with the same bytes. A member without an identity is
// checked by its bytes only.
type adapterLaunch struct {
	RegistryBundle  string            `json:",omitempty"`
	RegistryRuntime string            `json:",omitempty"`
	Registry        bool              `json:",omitempty"`
	RegistryEnv     map[string]string `json:",omitempty"`
	Program         string
	Args            []string
	Version         string
	Members         map[string][32]byte
	ClaudeOverride  string
	Identities      map[string]adapterFileIdentity
	// Harness names the adapter's harness. Empty means Claude Code.
	Harness                  string          `json:",omitempty"`
	AntigravityAuth          antigravityAuth `json:",omitempty"`
	AntigravityToolsVerified bool            `json:",omitempty"`
	// CodexOverride is the verified Codex program that a Codex adapter runs.
	CodexOverride string `json:",omitempty"`
	// CodexSearchPath is the folder of the verified ripgrep, which holds nothing else. The guard
	// puts it first on a Codex adapter's search path, as Codex's own package does (issue 1856).
	CodexSearchPath string `json:",omitempty"`
	// Tools holds the runner's tool-server definition for the profiles that use it at launch.
	Tools *acpToolServer `json:",omitempty"`
	// SignIn is the harness folder and the secret of a start's or a description's sign-in, which
	// the guard takes only from here (harness_home.go). Only the client's runner sets it.
	SignIn *harnessSignIn `json:",omitempty"`
	// Sandbox is the sandbox of the launch (sandbox_launch.go).
	Sandbox *sandboxLaunch `json:",omitempty"`
	// Native marks a launch of the harness's own terminal program in the interactive run mode
	// (interactive.go). Only the runner of an interactive start sets it.
	Native *nativeLaunch `json:",omitempty"`
}

// adapterFileIdentity names one file by its device and file number.
type adapterFileIdentity struct {
	Device, Inode uint64
}

const (
	// The transfer budget of one installation.
	adapterTransferBytes = 256 << 20
	adapterTransferLimit = 5 * time.Minute

	adapterStagingPrefix  = ".staging-"
	adapterDownloadPrefix = ".download-"
)

// adapterCache installs the pinned adapter into a private directory and resolves its launch.
// Only a description installs. A start resolves an installed entry and never fetches.
type adapterCache struct {
	root        string
	pin         adapterPin
	openArchive func(context.Context, string) (io.ReadCloser, error)
	// part replaces pin with an archive whose used members are stored under their listed names.
	part *adapterPart

	mu sync.Mutex
}

// resolve returns the verified launch of the cached entry. With install set it replaces
// a missing or damaged entry from one fresh archive first. Every failure is errGuardAdapter.
func (c *adapterCache) resolve(ctx context.Context, install bool) (adapterLaunch, error) {
	if c == nil || c.asset() == "" || c.version() == "" || c.part != nil && !validPartMembers(c.part) ||
		!filepath.IsAbs(c.root) || filepath.Clean(c.root) != c.root {
		return adapterLaunch{}, errGuardAdapter
	}
	entry := filepath.Join(c.root, c.version()+"-"+c.archiveChecksum())
	if launch, err := c.verifyEntry(entry); err == nil || !install {
		return launch, err
	}
	// Only installations take the lock. A start reads an entry that one rename
	// published, so it never waits for a transfer.
	c.mu.Lock()
	defer c.mu.Unlock()
	if launch, err := c.verifyEntry(entry); err == nil {
		return launch, nil
	}
	if c.openArchive == nil || ctx.Err() != nil || c.prepareRoot() != nil {
		return adapterLaunch{}, errGuardAdapter
	}
	c.removeLeftovers()
	if launch, err := c.repairPublication(entry); err == nil {
		return launch, nil
	}
	if _, err := os.Lstat(entry); !errors.Is(err, os.ErrNotExist) && removeAdapterTree(entry) != nil {
		return adapterLaunch{}, errGuardAdapter
	}
	if c.install(ctx, entry) != nil {
		return adapterLaunch{}, errGuardAdapter
	}
	return c.verifyEntry(entry)
}

// repairPublication finishes a publication that stopped after its rename and
// before its change of mode. Only a private directory of the owner qualifies,
// and the entry counts only when every member verifies after the change.
// The caller holds the cache lock.
func (c *adapterCache) repairPublication(entry string) (adapterLaunch, error) {
	if !privateAdapterDirectory(entry) || publishedAdapterDirectory(entry) {
		return adapterLaunch{}, errGuardAdapter
	}
	if os.Chmod(entry, 0o500) != nil || syncAdapterPath(entry) != nil || syncAdapterPath(c.root) != nil {
		return adapterLaunch{}, errGuardAdapter
	}
	return c.verifyEntry(entry)
}

// verifyEntry checks the private root, the published entry's read-only mode,
// the exact members, their sizes, modes and digests. An entry at its final
// name that is still writable is an unfinished publication and is not ready.
func (c *adapterCache) verifyEntry(entry string) (adapterLaunch, error) {
	if !privateAdapterDirectory(c.root) || !publishedAdapterDirectory(entry) {
		return adapterLaunch{}, errGuardAdapter
	}
	members := c.members()
	if !verifyAdapterLayout(entry, members, c.part != nil && c.part.Nested) {
		return adapterLaunch{}, errGuardAdapter
	}
	launch := adapterLaunch{
		Program: filepath.Join(entry, members[0].storedName()), Version: c.version(),
		Members:    make(map[string][32]byte, len(members)),
		Identities: make(map[string]adapterFileIdentity, len(members)),
	}
	for _, member := range members {
		path := filepath.Join(entry, member.storedName())
		identity, ok := verifyAdapterMember(path, member)
		if !ok {
			return adapterLaunch{}, errGuardAdapter
		}
		launch.Members[path] = member.digest
		launch.Identities[path] = identity
	}
	return launch, nil
}

func verifyAdapterLayout(entry string, members []adapterMember, nested bool) bool {
	if !nested {
		names, err := readAdapterDirectory(entry, len(members)+1)
		return err == nil && len(names) == len(members)
	}
	directories, files := make(map[string]bool), make(map[string]bool)
	for _, member := range members {
		name := member.storedName()
		files[name] = true
		for dir := filepath.Dir(name); dir != "."; dir = filepath.Dir(dir) {
			directories[dir] = true
		}
	}
	return filepath.WalkDir(entry, func(path string, file os.DirEntry, err error) error {
		if err != nil || path == entry {
			return err
		}
		name, err := filepath.Rel(entry, path)
		if err != nil || file.IsDir() && (!directories[name] || !publishedAdapterDirectory(path)) ||
			!file.IsDir() && !files[name] {
			return errGuardAdapter
		}
		return nil
	}) == nil
}

type adapterMember struct {
	name   string
	size   int64
	digest [32]byte
	// stored is the member's name in the entry. Empty means its name in the archive.
	stored string
}

func (m adapterMember) storedName() string {
	if m.stored != "" {
		return m.stored
	}
	return m.name
}

// members lists the members of the entry. The first one is the launched program.
func (c *adapterCache) members() []adapterMember {
	if c.part != nil {
		members := []adapterMember{partMember(c.part)}
		for _, extra := range c.part.Extras {
			members = append(members, extraMember(extra))
		}
		for i := range c.part.Companions {
			members = append(members, partMember(&c.part.Companions[i]))
		}
		return members
	}
	return []adapterMember{
		{name: adapterMemberName, size: c.pin.AdapterSize, digest: c.pin.AdapterSHA256},
		{name: adapterCompanionName, size: c.pin.CompanionSize, digest: c.pin.CompanionSHA256},
	}
}

func partMember(part *adapterPart) adapterMember {
	return adapterMember{name: part.Member, size: part.MemberSize, digest: part.MemberSHA256, stored: part.Stored}
}

func extraMember(extra adapterPartMember) adapterMember {
	return adapterMember{name: extra.Member, size: extra.Size, digest: extra.SHA256, stored: extra.Stored}
}

func (c *adapterCache) asset() string {
	if c.part != nil {
		return c.part.Asset
	}
	return c.pin.Asset
}

func (c *adapterCache) version() string {
	if c.part != nil {
		return c.part.Version
	}
	return c.pin.Version
}

func (c *adapterCache) archiveDigest() [32]byte {
	if c.part != nil {
		return c.part.ArchiveSHA256
	}
	return c.pin.ArchiveSHA256
}

func (c *adapterCache) archiveChecksum() string {
	if c.part != nil && c.part.ArchiveSHA512 != ([sha512.Size]byte{}) {
		return hex.EncodeToString(c.part.ArchiveSHA512[:])
	}
	digest := c.archiveDigest()
	return hex.EncodeToString(digest[:])
}

func privateAdapterDirectory(path string) bool {
	var stat unix.Stat_t
	return unix.Lstat(path, &stat) == nil && stat.Mode&unix.S_IFMT == unix.S_IFDIR &&
		stat.Mode&0o077 == 0 && int(stat.Uid) == os.Geteuid()
}

// A published entry is a directory of the owner that only the owner can read and search.
func publishedAdapterDirectory(path string) bool {
	var stat unix.Stat_t
	return unix.Lstat(path, &stat) == nil && stat.Mode&unix.S_IFMT == unix.S_IFDIR &&
		stat.Mode&0o7777 == 0o500 && int(stat.Uid) == os.Geteuid()
}

// readAdapterDirectory reads at most limit names of the entry, enough to see one name too many.
func readAdapterDirectory(path string, limit int) ([]string, error) {
	dir, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.Readdirnames(limit)
}

// verifyAdapterMember hashes one published member through a descriptor that matches its name.
func verifyAdapterMember(path string, member adapterMember) (adapterFileIdentity, bool) {
	var named unix.Stat_t
	if unix.Lstat(path, &named) != nil || !publishedAdapterMember(named, member.size) {
		return adapterFileIdentity{}, false
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return adapterFileIdentity{}, false
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	var opened unix.Stat_t
	if unix.Fstat(fd, &opened) != nil || opened.Dev != named.Dev || opened.Ino != named.Ino ||
		!publishedAdapterMember(opened, member.size) {
		return adapterFileIdentity{}, false
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(file, member.size+1))
	if err != nil || n != member.size || [sha256.Size]byte(hash.Sum(nil)) != member.digest {
		return adapterFileIdentity{}, false
	}
	return adapterFileIdentity{Device: uint64(opened.Dev), Inode: opened.Ino}, true
}

// A published member is a single-link regular file of the owner, readable and executable only by it.
func publishedAdapterMember(stat unix.Stat_t, size int64) bool {
	return stat.Mode&unix.S_IFMT == unix.S_IFREG && stat.Mode&0o7777 == 0o500 &&
		int(stat.Uid) == os.Geteuid() && stat.Nlink == 1 && stat.Size == size
}

func (c *adapterCache) prepareRoot() error {
	// The cache of the pinned bubblewrap or of Codex is a folder of the adapter cache, which a new
	// client has not made yet when its first probe finds no system bubblewrap (rule 7).
	if err := os.Mkdir(filepath.Dir(c.root), 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := os.Mkdir(c.root, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if !privateAdapterDirectory(c.root) {
		return errGuardAdapter
	}
	return nil
}

// removeLeftovers removes staging names that an interrupted installation left behind.
// The state folder lock and the cache lock make every such name stale.
func (c *adapterCache) removeLeftovers() {
	names, err := func() ([]string, error) {
		dir, err := os.Open(c.root)
		if err != nil {
			return nil, err
		}
		defer dir.Close()
		return dir.Readdirnames(-1)
	}()
	if err != nil {
		return
	}
	for _, name := range names {
		if strings.HasPrefix(name, adapterStagingPrefix) || strings.HasPrefix(name, adapterDownloadPrefix) {
			_ = removeAdapterTree(filepath.Join(c.root, name))
		}
	}
}

// removeAdapterTree removes a cache name. A published directory is read-only to its owner.
func removeAdapterTree(path string) error {
	if err := filepath.WalkDir(path, func(path string, file os.DirEntry, err error) error {
		if err != nil || !file.IsDir() {
			return err
		}
		return os.Chmod(path, 0o700)
	}); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.RemoveAll(path)
}

// install fetches the archive into a private file, verifies it and its exact members,
// and publishes the entry by one rename inside the root.
func (c *adapterCache) install(ctx context.Context, entry string) (result error) {
	download, err := os.CreateTemp(c.root, adapterDownloadPrefix)
	if err != nil {
		return err
	}
	defer func() {
		_ = download.Close()
		_ = os.Remove(download.Name())
	}()
	staging, err := os.MkdirTemp(c.root, adapterStagingPrefix)
	if err != nil {
		return err
	}
	defer func() {
		if result != nil {
			_ = removeAdapterTree(staging)
		}
	}()

	members := c.members()
	if c.part != nil && len(c.part.Companions) > 0 {
		// The part's own archive holds its member and its extras; each companion's archive holds one
		// more.
		own := 1 + len(c.part.Extras)
		if err := c.installArchive(ctx, download, staging, c.asset(), c.archiveDigest(), members[:own]); err != nil {
			return err
		}
		for i, companion := range c.part.Companions {
			if err := c.installCompanion(ctx, staging, companion, members[own+i:own+i+1]); err != nil {
				return err
			}
		}
	} else if err := c.installArchive(ctx, download, staging, c.asset(), c.archiveDigest(), members); err != nil {
		return err
	}
	if c.part != nil && c.part.Nested {
		if err := filepath.WalkDir(staging, func(path string, file os.DirEntry, err error) error {
			if err != nil || !file.IsDir() || path == staging {
				return err
			}
			return errors.Join(os.Chmod(path, 0o500), syncAdapterPath(path))
		}); err != nil {
			return err
		}
	}
	if err := syncAdapterPath(staging); err != nil {
		return err
	}
	// macOS refuses to rename a directory that its owner cannot write, because
	// the rename rewrites the directory's own parent entry. So the entry becomes
	// read-only only after the rename. Until then it is not ready: a start
	// refuses it, and the next description finishes or replaces it.
	if err := os.Rename(staging, entry); err != nil {
		return err
	}
	if err := os.Chmod(entry, 0o500); err != nil {
		_ = removeAdapterTree(entry)
		return err
	}
	if err := errors.Join(syncAdapterPath(entry), syncAdapterPath(c.root)); err != nil {
		_ = removeAdapterTree(entry)
		return err
	}
	return nil
}

// installArchive fetches one archive into file and extracts the given members into staging.
// installCompanion downloads one companion's archive into a file of its own and stores its member.
func (c *adapterCache) installCompanion(ctx context.Context, staging string, companion adapterPart, members []adapterMember) error {
	file, err := os.CreateTemp(c.root, adapterDownloadPrefix)
	if err != nil {
		return err
	}
	defer func() {
		_ = file.Close()
		_ = os.Remove(file.Name())
	}()
	return c.installArchive(ctx, file, staging, companion.Asset, companion.ArchiveSHA256, members)
}

func (c *adapterCache) installArchive(ctx context.Context, file *os.File, staging, asset string, digest [32]byte, members []adapterMember) error {
	size, err := c.fetch(ctx, file, asset, digest)
	if err != nil {
		return err
	}
	switch {
	case strings.HasSuffix(asset, ".zip"):
		return c.extractZip(file, size, staging, members)
	case strings.HasSuffix(asset, ".tar.gz") || strings.HasSuffix(asset, ".tgz"):
		return c.extractTar(file, staging, members)
	}
	return errGuardAdapter
}

// fetch copies at most the transfer budget into file within five minutes and checks the archive digest.
func (c *adapterCache) fetch(ctx context.Context, file *os.File, asset string, digest [32]byte) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, adapterTransferLimit)
	defer cancel()
	body, err := c.openArchive(ctx, asset)
	if err != nil {
		return 0, errGuardAdapter
	}
	defer body.Close()
	hash := sha256.New()
	want := digest[:]
	limit := int64(adapterTransferBytes)
	if c.part != nil && asset == c.part.Asset && c.part.ArchiveSHA512 != ([sha512.Size]byte{}) {
		hash, want, limit = sha512.New(), c.part.ArchiveSHA512[:], c.part.ArchiveLimit
	}
	n, err := io.Copy(io.MultiWriter(file, hash),
		io.LimitReader(adapterContextReader{ctx: ctx, reader: body}, limit+1))
	if err != nil || n > limit || ctx.Err() != nil || !bytes.Equal(hash.Sum(nil), want) {
		return 0, errGuardAdapter
	}
	if err := file.Sync(); err != nil {
		return 0, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	return n, nil
}

// adapterContextReader ends a transfer whose reader does not watch the deadline itself.
type adapterContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r adapterContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// adapterExtraction admits each expected member exactly once.
// A part's archive may hold other members, which are skipped.
type adapterExtraction struct {
	expected   map[string]adapterMember
	seen       map[string]bool
	dir        string
	skipOthers bool
}

func (c *adapterCache) newExtraction(dir string, members []adapterMember) *adapterExtraction {
	x := &adapterExtraction{
		expected: make(map[string]adapterMember, len(members)), seen: make(map[string]bool, len(members)),
		dir: dir, skipOthers: c.part != nil,
	}
	for _, member := range members {
		x.expected[member.name] = member
	}
	return x
}

func (x *adapterExtraction) write(name string, regular bool, size int64, data io.Reader) error {
	member, ok := x.expected[name]
	if !ok && x.skipOthers {
		return nil
	}
	if !ok || x.seen[name] || !regular || size != member.size {
		return errGuardAdapter
	}
	x.seen[name] = true
	path := filepath.Join(x.dir, member.storedName())
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o700)
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(data, member.size+1))
	if err != nil || n != member.size || [sha256.Size]byte(hash.Sum(nil)) != member.digest {
		return errGuardAdapter
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Chmod(0o500); err != nil {
		return err
	}
	return file.Close()
}

func (x *adapterExtraction) complete() error {
	if len(x.seen) != len(x.expected) {
		return errGuardAdapter
	}
	return nil
}

func (c *adapterCache) extractTar(file *os.File, dir string, members []adapterMember) error {
	compressed, err := gzip.NewReader(file)
	if err != nil {
		return errGuardAdapter
	}
	defer compressed.Close()
	archive := tar.NewReader(compressed)
	x := c.newExtraction(dir, members)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return errGuardAdapter
		}
		// Older writers mark a regular file with the deprecated zero type.
		regular := header.Typeflag == tar.TypeReg || header.Typeflag == tar.TypeRegA
		if c.part != nil && c.part.ArchiveSHA512 != ([64]byte{}) {
			regular = regular && header.Mode&0o111 != 0
		}
		if err := x.write(header.Name, regular, header.Size, archive); err != nil {
			return err
		}
	}
	return x.complete()
}

func (c *adapterCache) extractZip(file *os.File, size int64, dir string, members []adapterMember) error {
	archive, err := zip.NewReader(file, size)
	if err != nil {
		return errGuardAdapter
	}
	x := c.newExtraction(dir, members)
	for _, member := range archive.File {
		data, err := member.Open()
		if err != nil {
			return errGuardAdapter
		}
		err = x.write(member.Name, member.Mode().IsRegular(), int64(member.UncompressedSize64), data)
		_ = data.Close()
		if err != nil {
			return err
		}
	}
	return x.complete()
}

func syncAdapterPath(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// adapterReleaseArchive fetches one asset of the pinned tag from the adapter's public release page.
// It sends no credential. Only a description reaches it.
func adapterReleaseArchive(ctx context.Context, asset string) (io.ReadCloser, error) {
	return adapterFetch(ctx, "https://github.com/"+adapterReleaseRepository+"/releases/download/"+adapterReleaseTag+"/"+asset)
}

// adapterFetch fetches one public archive over HTTPS. It sends no credential.
func adapterFetch(ctx context.Context, address string) (io.ReadCloser, error) {
	if !strings.HasPrefix(address, "https://") {
		return nil, errGuardAdapter
	}
	client := &http.Client{CheckRedirect: func(request *http.Request, via []*http.Request) error {
		if request.URL.Scheme != "https" || len(via) > 5 {
			return errGuardAdapter
		}
		return nil
	}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errGuardAdapter
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, errGuardAdapter
	}
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		return nil, errGuardAdapter
	}
	return response.Body, nil
}

type adapterCacheHooksKey struct{}
type adapterFixturePinKey struct{}

type adapterCacheHooks struct {
	openArchive func(context.Context, string) (io.ReadCloser, error)
	onResolve   func(install bool)
}

// WithAdapterCacheHooks supplies a local transport and a resolution observer to the adapter
// cache of a runner constructed with the returned context. Tests use it; the client does not.
func WithAdapterCacheHooks(ctx context.Context, openArchive func(context.Context, string) (io.ReadCloser, error), onResolve func(install bool)) context.Context {
	return context.WithValue(ctx, adapterCacheHooksKey{}, adapterCacheHooks{openArchive: openArchive, onResolve: onResolve})
}

// AdapterFixturePin names a local archive and its two members in place of the release pin of
// this host. Tests use it; the client does not.
type AdapterFixturePin struct {
	Asset, Version                                string
	ArchiveSHA256, AdapterSHA256, CompanionSHA256 [32]byte
	AdapterSize, CompanionSize                    int64
}

// WithAdapterFixturePin supplies the pin for a local adapter fixture to the
// cache of a runner constructed with the returned context.
func WithAdapterFixturePin(ctx context.Context, pin AdapterFixturePin) context.Context {
	return context.WithValue(ctx, adapterFixturePinKey{}, pin)
}

// newAdapterResolver returns the resolution of the pinned adapter for this host from the cache at root.
func newAdapterResolver(ctx context.Context, root string) func(context.Context, bool) (adapterLaunch, error) {
	pin, _ := adapterPinForPlatform(hostAdapterPlatform())
	if fixture, ok := ctx.Value(adapterFixturePinKey{}).(AdapterFixturePin); ok {
		pin = adapterPin(fixture)
	}
	cache := &adapterCache{root: root, pin: pin, openArchive: adapterReleaseArchive}
	hooks, _ := ctx.Value(adapterCacheHooksKey{}).(adapterCacheHooks)
	if hooks.openArchive != nil {
		cache.openArchive = hooks.openArchive
	}
	return func(ctx context.Context, install bool) (adapterLaunch, error) {
		if hooks.onResolve != nil {
			hooks.onResolve(install)
		}
		return cache.resolve(ctx, install)
	}
}
