package architecture

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ScanVersion is the version of the meaning of ArchitectureScan that this package writes.
const ScanVersion = 1

// engineVersion is the version of how this package reads and classifies one file. A cache entry
// of another version is ignored. Raise it when the reading of a file changes without a change of
// FactsVersion.
const engineVersion = 5

// The steps of a scan, as ArchitectureScanStatus.step names them.
const (
	StepListing = "listing"
	StepReading = "reading"
	StepLinking = "linking"
	StepPacking = "packing"
)

// The reasons of ArchitectureScanFile.skipped.
const (
	skipTooLarge    = "too_large"
	skipBinary      = "binary"
	skipUnreadable  = "unreadable"
	skipBudget      = "budget"
	skipPrivate     = "private"
	skipUnsupported = "unsupported"
)

// The defaults and the bounds of ArchitectureLimits.
const (
	defaultMaxFiles       = 30_000
	boundMaxFiles         = 60_000
	defaultMaxFileBytes   = 2 << 20
	boundMaxFileBytes     = 4 << 20
	defaultMaxTotalBytes  = 384 << 20
	boundMaxTotalBytes    = 1 << 30
	defaultMaxSeconds     = 300
	boundMaxSeconds       = 900
	defaultMaxResultBytes = 32 << 20
	boundMaxResultBytes   = 64 << 20
	// maxWorkers is the most goroutines that read files at once.
	maxWorkers = 4
)

// limits are the bounds of one scan after the defaults were applied.
type limits struct {
	files       int
	fileBytes   int64
	totalBytes  int64
	seconds     int
	resultBytes int
}

func bounded[T int | int64](value, fallback, most T) T {
	if value <= 0 {
		return fallback
	}
	return min(value, most)
}

// resolveLimits applies the defaults and the bounds of ArchitectureLimits.
func resolveLimits(given *linkv1.ArchitectureLimits) limits {
	return limits{
		files:       bounded(int(given.GetMaxFiles()), defaultMaxFiles, boundMaxFiles),
		fileBytes:   bounded(int64(given.GetMaxFileBytes()), defaultMaxFileBytes, boundMaxFileBytes),
		totalBytes:  bounded(int64(min(given.GetMaxTotalBytes(), 1<<40)), defaultMaxTotalBytes, boundMaxTotalBytes),
		seconds:     bounded(int(given.GetMaxSeconds()), defaultMaxSeconds, boundMaxSeconds),
		resultBytes: bounded(int(given.GetMaxResultBytes()), defaultMaxResultBytes, boundMaxResultBytes),
	}
}

// Progress is how far a scan is.
type Progress struct {
	Step string
	// Done and Total count the files that the scan reads. Reused counts those from the cache.
	Done, Total, Reused uint32
	Preview             *web.ArchitecturePreview
}

// Options configure one scan.
type Options struct {
	// Limits bounds the scan. Nil and zero fields mean the defaults.
	Limits *linkv1.ArchitectureLimits
	// StateDir is the client's state folder. The scan keeps its cache below it. Empty keeps no cache.
	StateDir string
	// IgnoreCache reads every file again. The scan still writes its cache.
	IgnoreCache bool
	// Progress is called when the scan moves on. It must return at once.
	Progress func(Progress)
	// Screen masks the sentences of comments that the scan holds, with the client's outgoing
	// filter. Nil keeps them as they are.
	Screen func(text []byte) ([]byte, error)
	// Since is the commit of the scan before this one. The scan then lists the commits since it.
	// Empty lists none.
	Since string
	// Now is the clock. Nil uses time.Now.
	Now func() time.Time
	// open opens one tracked file. Tests replace it.
	open opener
}

// scanFile is one tracked file while a scan works on it.
type scanFile struct {
	rec      record
	category linkv1.ArchitectureFileCategory
	hints    []string
	language string
	lines    uint32
	skipped  string
	doc      string
	facts    *FileFacts
	// A draft retains its declarations for disambiguation and the file cache only.
	draft       *FileFacts
	protoSource string
	// generated is true when the content says that a tool wrote the file.
	generated bool
	// failed is true when the analyzer of the file's language broke on it.
	failed bool
	// read is true for a file that the scan means to read.
	read   bool
	reused bool
	// process and pkg are set by the join step.
	process string
	pkg     string
}

// readPriority orders the files for the budget: the code of the product comes first, and what a
// tool or another project wrote comes last.
func readPriority(category linkv1.ArchitectureFileCategory) int {
	switch category {
	case catCode:
		return 0
	case catConfiguration:
		return 1
	case catTooling:
		return 2
	case catTest:
		return 3
	case catDocumentation:
		return 4
	case catGenerated:
		return 5
	case catData:
		return 6
	case catLock:
		return 7
	}
	return 8
}

// analyzed reports whether the files of a category are given to an analyzer. Code that another
// project wrote, lock files and data are counted and not parsed.
func analyzed(category linkv1.ArchitectureFileCategory) bool {
	switch category {
	case catVendored, catLock, catData, catAsset, catPrivate, catDocumentation:
		return false
	}
	return true
}

// ErrNotCheckout says that the folder of a scan is not a Git checkout.
var ErrNotCheckout = errors.New("architecture: the folder is not a Git checkout")

// Scan reads the tracked files of the checkout at root and returns what they show. It runs no
// program of the repository, reads no file that Git ignores or does not track, opens no private
// file and follows no symbolic link. It writes nothing into the checkout.
func Scan(ctx context.Context, root string, opts Options) (*linkv1.ArchitectureScan, error) {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	started := now()
	wall := time.Now()
	bounds := resolveLimits(opts.Limits)
	progress := func(p Progress) {
		if opts.Progress != nil {
			opts.Progress(p)
		}
	}
	open := opts.open
	if open == nil {
		open = openTracked
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, ErrNotCheckout
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return nil, ErrNotCheckout
	}
	handle, err := os.OpenRoot(resolved)
	if err != nil {
		return nil, ErrNotCheckout
	}
	defer handle.Close()

	deadline := wall.Add(time.Duration(bounds.seconds) * time.Second)
	timed, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	progress(Progress{Step: StepListing})
	inv, err := takeInventory(timed, resolved, handle, open)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, errors.New("architecture: listing the tracked files took longer than the scan may work")
		}
		return nil, err
	}

	var store *cache
	var cached map[string]*cachedFile
	if opts.StateDir != "" {
		store = openCache(opts.StateDir, resolved)
		if !opts.IgnoreCache {
			cached = store.loadFacts()
		}
	}

	files := make([]*scanFile, len(inv.Files))
	for i, rec := range inv.Files {
		file := &scanFile{rec: rec, language: LanguageOf(rec.Path)}
		file.category, file.hints = classifyPath(rec.Path)
		switch {
		case file.category == catPrivate:
			file.skipped = skipPrivate
		case rec.Kind != entryRegular:
			file.skipped = skipUnreadable
		case file.category == catAsset && strings.ToLower(filepath.Ext(rec.Path)) != ".svg":
			file.skipped = skipBinary
		case rec.Size > bounds.fileBytes:
			file.skipped = skipTooLarge
		default:
			file.read = true
		}
		files[i] = file
	}

	// The budget is decided before any file is read, from the sizes alone, so that the same
	// checkout gives the same result.
	order := make([]int, 0, len(files))
	for i, file := range files {
		if file.read {
			order = append(order, i)
		}
	}
	sort.SliceStable(order, func(a, b int) bool {
		return readPriority(files[order[a]].category) < readPriority(files[order[b]].category)
	})
	var total int64
	kept := order[:0]
	for position, index := range order {
		file := files[index]
		if position >= bounds.files || total+file.rec.Size > bounds.totalBytes {
			file.read, file.skipped = false, skipBudget
			continue
		}
		total += file.rec.Size
		kept = append(kept, index)
	}
	order = kept

	var preview scanPreview
	var done, reused atomic.Uint32
	report := func() {
		progress(Progress{Step: StepReading, Done: done.Load(), Preview: preview.snapshot(), Total: uint32(len(order)), Reused: reused.Load()})
	}
	report()
	workers := min(maxWorkers, max(runtime.GOMAXPROCS(0), 1), max(len(order), 1))
	jobs := make(chan int)
	var wait sync.WaitGroup
	for range workers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for index := range jobs {
				file := files[index]
				if timed.Err() != nil {
					file.read, file.skipped = false, skipBudget
					continue
				}
				if entry := cached[file.rec.Path]; entry != nil && entry.usable(file) {
					entry.apply(file)
					reused.Add(1)
				} else {
					readFile(handle, open, file, bounds.fileBytes)
				}
				if testEvidence(file.facts) && ambiguousScript(file.rec.Path, file.category) {
					file.category = catTest
				}
				if opts.Progress != nil {
					preview.parsed(file)
				}
				if count := done.Add(1); count <= 12 || count%64 == 0 {
					report()
				}
			}
		}()
	}
	for _, index := range order {
		jobs <- index
	}
	close(jobs)
	wait.Wait()
	report()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	timedOut := timed.Err() != nil

	progress(Progress{Step: StepLinking, Preview: preview.snapshot(), Done: done.Load(), Total: uint32(len(order)), Reused: reused.Load()})
	link := &joiner{files: files, inv: inv, root: handle, open: open, bounds: bounds, timedOut: timedOut}
	scan := link.join(ctx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	scan.Version = ScanVersion
	scan.ScannedAt = timestamppb.New(started)
	if commits, partial := listCommits(ctx, resolved, opts.Since, inv.Revision); commits != nil || partial {
		addCommitLines(ctx, resolved, opts.Since, inv.Revision, commits)
		scan.Commits, scan.CommitsSince, scan.CommitsPartial = commits, opts.Since, partial
	}
	scan.FilesReused = reused.Load()
	scan.Seconds = uint32(time.Since(wall).Round(time.Second) / time.Second)
	if opts.Screen != nil {
		screenScan(scan, opts.Screen)
	}
	if store != nil {
		store.saveFacts(files)
		store.saveRecords(inv)
	}
	return scan, nil
}

// readFile reads one file and gives it to the analyzer of its language.
func readFile(root *os.Root, open opener, file *scanFile, limit int64) {
	handle, err := open(root, file.rec.Path)
	if err != nil {
		file.skipped = skipUnreadable
		return
	}
	defer handle.Close()
	info, err := handle.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.skipped = skipUnreadable
		return
	}
	content, err := io.ReadAll(io.LimitReader(handle, limit+1))
	if err != nil {
		file.skipped = skipUnreadable
		return
	}
	if int64(len(content)) > limit {
		file.skipped = skipTooLarge
		return
	}
	analyzeContent(file, content)
}

// analyzeContent fills a file from its content. It is a function of the path and the content
// alone, so its result is kept in the cache.
func analyzeContent(file *scanFile, content []byte) {
	if looksBinary(content) {
		file.skipped = skipBinary
		return
	}
	file.lines = countLines(content)
	file.generated = looksGenerated(content)
	if file.category == catGenerated || file.generated && file.category == catCode {
		file.protoSource = generatedProtoSource(content)
	}
	if !analyzed(file.category) && !(file.category == catDocumentation && file.language == LangProto) {
		if file.category == catDocumentation && file.language == LangMarkdown {
			file.doc = markdownTitle(content)
		}
		return
	}
	analyzer := AnalyzerFor(file.language)
	if analyzer == nil {
		if programmingLanguages[file.language] {
			file.skipped = skipUnsupported
		}
		return
	}
	func() {
		defer func() {
			if recover() != nil {
				file.facts, file.failed = nil, true
			}
		}()
		file.facts = analyzer.Analyze(file.rec.Path, file.language, content)
	}()
	if file.facts != nil {
		trimFacts(file.facts)
	}
}

// trimFacts applies the limits of one file's facts, whatever analyzer wrote them.
func trimFacts(facts *FileFacts) {
	if len(facts.Symbols) > MaxSymbols {
		facts.Symbols = facts.Symbols[:MaxSymbols]
	}
	if len(facts.Imports) > MaxImports {
		facts.Imports = facts.Imports[:MaxImports]
	}
	if len(facts.Uses) > MaxUses {
		facts.Uses = facts.Uses[:MaxUses]
	}
	if len(facts.Endpoints) > MaxEndpoints {
		facts.Endpoints = facts.Endpoints[:MaxEndpoints]
	}
	if len(facts.RemoteCalls) > MaxRemoteCalls {
		facts.RemoteCalls = facts.RemoteCalls[:MaxRemoteCalls]
	}
	if len(facts.StoreUses) > MaxStoreUses {
		facts.StoreUses = facts.StoreUses[:MaxStoreUses]
	}
	if len(facts.Externals) > 400 {
		facts.Externals = facts.Externals[:400]
	}
	if len(facts.Entries) > 100 {
		facts.Entries = facts.Entries[:100]
	}
	if len(facts.Screens) > 200 {
		facts.Screens = facts.Screens[:200]
	}
	if len(facts.Mounts) > 200 {
		facts.Mounts = facts.Mounts[:200]
	}
}

// markdownTitle returns the first heading or the first line of a document.
func markdownTitle(content []byte) string {
	if len(content) > 4096 {
		content = content[:4096]
	}
	fenced := false
	for _, line := range strings.Split(string(content), "\n") {
		text := strings.TrimSpace(line)
		if strings.HasPrefix(text, "---") || strings.HasPrefix(text, "```") {
			fenced = !fenced
			continue
		}
		if fenced || text == "" || strings.HasPrefix(text, "<") || strings.HasPrefix(text, "[") || strings.HasPrefix(text, "!") {
			continue
		}
		return cutDoc(FirstSentence(strings.TrimSpace(strings.TrimLeft(text, "#"))), MaxDocBytes)
	}
	return ""
}

// screenScan passes every sentence of a comment through the client's outgoing filter in one
// call. A filter that fails or that changes the number of lines removes the sentences.
func screenScan(scan *linkv1.ArchitectureScan, screen func([]byte) ([]byte, error)) {
	var fields []*string
	for _, file := range scan.Files {
		if file.Doc != "" {
			fields = append(fields, &file.Doc)
		}
		for _, symbol := range file.Symbols {
			if symbol.Doc != "" {
				fields = append(fields, &symbol.Doc)
			}
		}
	}
	for _, endpoint := range scan.Endpoints {
		if endpoint.Doc != "" {
			fields = append(fields, &endpoint.Doc)
		}
	}
	if len(fields) == 0 {
		return
	}
	lines := make([]string, len(fields))
	for i, field := range fields {
		lines[i] = strings.ReplaceAll(*field, "\n", " ")
	}
	masked, err := screen([]byte(strings.Join(lines, "\n")))
	parts := strings.Split(string(masked), "\n")
	if err != nil || len(parts) != len(fields) {
		for _, field := range fields {
			*field = ""
		}
		return
	}
	for i, field := range fields {
		*field = parts[i]
	}
}

// Pack writes a scan in the binary encoding of Protocol Buffers, compressed with gzip. A result
// that is larger than most bytes loses detail, the least needed first, and says so in a gap. The
// same scan gives the same bytes.
func Pack(scan *linkv1.ArchitectureScan, most int) ([]byte, error) {
	if most <= 0 {
		most = defaultMaxResultBytes
	}
	for stage := 0; ; stage++ {
		packed, err := packOnce(scan)
		if err != nil {
			return nil, err
		}
		if len(packed) <= most {
			return packed, nil
		}
		if stage >= 3 {
			return nil, fmt.Errorf("architecture: the result of %d bytes is larger than the limit of %d bytes", len(packed), most)
		}
		scan = proto.CloneOf(scan)
		dropped := 0
		for _, file := range scan.Files {
			switch stage {
			case 0:
				dropped += len(file.References)
				file.References = nil
			case 1:
				if file.Category != catCode {
					dropped += len(file.Symbols) + len(file.Imports)
					file.Symbols, file.Imports = nil, nil
				}
			default:
				dropped += len(file.Symbols) + len(file.Imports)
				file.Symbols, file.Imports = nil, nil
			}
		}
		what := []string{"The uses of definitions were left out", "The definitions and imports of files that are not product code were left out", "The definitions and imports of every file were left out"}[stage]
		scan.Partial = true
		scan.Gaps = append(scan.Gaps, &linkv1.ArchitectureScanGap{
			Kind: "budget", Count: uint32(min(dropped, 1<<31)),
			Sentence: fmt.Sprintf("%s, because the result was larger than the limit of %d bytes.", what, most),
		})
	}
}

func packOnce(scan *linkv1.ArchitectureScan) ([]byte, error) {
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(scan)
	if err != nil {
		return nil, err
	}
	var packed bytes.Buffer
	writer, err := gzip.NewWriterLevel(&packed, gzip.BestSpeed)
	if err != nil {
		return nil, err
	}
	if _, err := writer.Write(raw); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return packed.Bytes(), nil
}

// Unpack reads a scan that Pack wrote.
func Unpack(packed []byte) (*linkv1.ArchitectureScan, error) {
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(reader, 1<<30))
	if err != nil {
		return nil, err
	}
	scan := &linkv1.ArchitectureScan{}
	if err := proto.Unmarshal(raw, scan); err != nil {
		return nil, err
	}
	return scan, nil
}
