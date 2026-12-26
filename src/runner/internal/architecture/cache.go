package architecture

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
)

// The cache of the scans lives in the client's state folder, in one folder for each checkout:
//
//	<state>/architecture/<key of the checkout>/facts.gz       the facts of each file, by content hash
//	<state>/architecture/<key of the checkout>/index.gz       the paths and hashes of facts.gz
//	<state>/architecture/<key of the checkout>/records-*.gz   the file records of the last scans
//	<state>/architecture/<key of the checkout>/result-*.gz    the results of the last finished jobs
//	<state>/architecture/<key of the checkout>/result-*.json  the status of each of those jobs
//
// Nothing of it is in the checkout. Every file is replaced whole, so a reader never sees half of one.
const (
	cacheFolder = "architecture"
	factsFile   = "facts.gz"
	indexFile   = "index.gz"
	// keptRecords is the number of scans whose file records stay for a probe to compare with.
	keptRecords = 6
	// keptResults is the number of finished results that stay for one checkout.
	keptResults = 3
	// maxCacheBytes bounds the whole folder of the cache, over every checkout.
	maxCacheBytes = 512 << 20
	// maxFactsBytes is the largest compressed facts file that a scan writes or reads.
	maxFactsBytes = 96 << 20
)

// cache is the cache folder of one checkout.
type cache struct {
	root string
	dir  string
}

// checkoutKey names the cache folder of a checkout by the hash of its resolved path.
func checkoutKey(root string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(root)))
	return hex.EncodeToString(sum[:12])
}

func openCache(stateDir, root string) *cache {
	return &cache{root: filepath.Join(stateDir, cacheFolder), dir: filepath.Join(stateDir, cacheFolder, checkoutKey(root))}
}

// cacheSignature tells whether facts that were written earlier are still what this client would
// write: the versions and the languages that have an analyzer.
func cacheSignature() string {
	return strconv.Itoa(FactsVersion) + "/" + strconv.Itoa(engineVersion) + "/" + strings.Join(Languages(), ",")
}

// cachedFile is what the cache keeps of one file that a scan read.
type cachedFile struct {
	Path        string     `json:"p"`
	Hash        string     `json:"h"`
	Language    string     `json:"g,omitempty"`
	Lines       uint32     `json:"n,omitempty"`
	Skipped     string     `json:"s,omitempty"`
	Doc         string     `json:"d,omitempty"`
	Generated   bool       `json:"t,omitempty"`
	ProtoSource string     `json:"source,omitempty"`
	Failed      bool       `json:"x,omitempty"`
	Facts       *FileFacts `json:"f,omitempty"`
}

// usable reports whether an entry of the cache describes the content that a file holds now.
func (c *cachedFile) usable(file *scanFile) bool {
	return c.Hash == file.rec.Hash && c.Language == file.language && cacheable(file.rec.Hash)
}

// cacheable reports whether a hash names content. The name of a modified file that the scan may
// not open is made of its size and time, and says nothing that a cache could trust.
func cacheable(hash string) bool { return hash != "" && !strings.HasPrefix(hash, "stat:") }

func (c *cachedFile) apply(file *scanFile) {
	file.lines, file.skipped, file.doc, file.generated, file.failed = c.Lines, c.Skipped, c.Doc, c.Generated, c.Failed
	file.facts, file.protoSource = c.Facts, c.ProtoSource
	file.reused = true
}

func (c *cache) write(name string, data []byte) bool {
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return false
	}
	return state.WriteAtomic(c.dir, name, data) == nil
}

func gzipBytes(write func(w *bufio.Writer)) []byte {
	var packed bytes.Buffer
	compressor, _ := gzip.NewWriterLevel(&packed, gzip.BestSpeed)
	buffered := bufio.NewWriter(compressor)
	write(buffered)
	_ = buffered.Flush()
	_ = compressor.Close()
	return packed.Bytes()
}

// readGzip opens a compressed file of the cache. A file that is missing or larger than most gives nil.
func (c *cache) readGzip(name string, most int64) *bufio.Scanner {
	info, err := os.Stat(filepath.Join(c.dir, name))
	if err != nil || info.Size() > most {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(c.dir, name))
	if err != nil {
		return nil
	}
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 1<<16), 64<<20)
	return scanner
}

// loadFacts reads the facts of the files that the last scan read. A cache of another version, or
// of another set of analyzers, gives nothing.
func (c *cache) loadFacts() map[string]*cachedFile {
	scanner := c.readGzip(factsFile, maxFactsBytes)
	if scanner == nil || !scanner.Scan() || scanner.Text() != cacheSignature() {
		return nil
	}
	entries := map[string]*cachedFile{}
	for scanner.Scan() {
		entry := &cachedFile{}
		if json.Unmarshal(scanner.Bytes(), entry) != nil || entry.Path == "" {
			continue
		}
		entries[entry.Path] = entry
	}
	if scanner.Err() != nil {
		return nil
	}
	return entries
}

// saveFacts writes the facts of every file that this scan read or reused, and their index.
func (c *cache) saveFacts(files []*scanFile) {
	facts := gzipBytes(func(w *bufio.Writer) {
		w.WriteString(cacheSignature() + "\n")
		encoder := json.NewEncoder(w)
		for _, file := range files {
			if !file.read || !cacheable(file.rec.Hash) || file.skipped == skipTooLarge || file.skipped == skipUnreadable || file.skipped == skipBudget {
				continue
			}
			facts := file.facts
			if file.draft != nil {
				facts = file.draft
			}
			_ = encoder.Encode(&cachedFile{
				Path: file.rec.Path, Hash: file.rec.Hash, Language: file.language, Lines: file.lines, Skipped: file.skipped,
				Doc: file.doc, Generated: file.generated, Failed: file.failed, Facts: facts, ProtoSource: file.protoSource,
			})
		}
	})
	if len(facts) > maxFactsBytes {
		_ = os.Remove(filepath.Join(c.dir, factsFile))
		_ = os.Remove(filepath.Join(c.dir, indexFile))
		return
	}
	index := gzipBytes(func(w *bufio.Writer) {
		w.WriteString(cacheSignature() + "\n")
		for _, file := range files {
			if !file.read || !cacheable(file.rec.Hash) || file.skipped == skipTooLarge || file.skipped == skipUnreadable || file.skipped == skipBudget {
				continue
			}
			w.WriteString(file.rec.Hash + "\t" + file.rec.Path + "\n")
		}
	})
	if c.write(factsFile, facts) {
		c.write(indexFile, index)
	}
}

// cachedCount counts the files of an inventory whose facts the cache holds.
func (c *cache) cachedCount(inv *inventory) uint32 {
	scanner := c.readGzip(indexFile, maxFactsBytes)
	if scanner == nil || !scanner.Scan() || scanner.Text() != cacheSignature() {
		return 0
	}
	held := map[string]string{}
	for scanner.Scan() {
		if hash, name, ok := strings.Cut(scanner.Text(), "\t"); ok {
			held[name] = hash
		}
	}
	var count uint32
	for _, file := range inv.Files {
		if held[file.Path] == file.Hash && cacheable(file.Hash) {
			count++
		}
	}
	return count
}

func recordsName(fingerprint string) string { return "records-" + fingerprint + ".gz" }

// validFingerprint accepts the hexadecimal SHA-256 that a scan writes.
func validFingerprint(fingerprint string) bool {
	if len(fingerprint) != 64 {
		return false
	}
	for _, r := range fingerprint {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// saveRecords keeps the path and the hash of every file of a scan, so that a later probe can say
// which files changed since.
func (c *cache) saveRecords(inv *inventory) {
	data := gzipBytes(func(w *bufio.Writer) {
		for _, file := range inv.Files {
			w.WriteString(file.Hash + "\t" + file.Path + "\n")
		}
	})
	if c.write(recordsName(inv.Fingerprint), data) {
		c.keepNewest("records-", ".gz", keptRecords)
	}
}

// loadRecords reads the file records of the scan with a fingerprint.
func (c *cache) loadRecords(fingerprint string) (map[string]string, bool) {
	if !validFingerprint(fingerprint) {
		return nil, false
	}
	scanner := c.readGzip(recordsName(fingerprint), maxFactsBytes)
	if scanner == nil {
		return nil, false
	}
	records := map[string]string{}
	for scanner.Scan() {
		if hash, name, ok := strings.Cut(scanner.Text(), "\t"); ok {
			records[name] = hash
		}
	}
	return records, scanner.Err() == nil
}

// keepNewest removes all but the newest files of the checkout's folder with a prefix and a suffix.
func (c *cache) keepNewest(prefix, suffix string, keep int) {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	type aged struct {
		name string
		at   time.Time
	}
	var found []aged
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) || !strings.HasSuffix(entry.Name(), suffix) {
			continue
		}
		if info, err := entry.Info(); err == nil {
			found = append(found, aged{entry.Name(), info.ModTime()})
		}
	}
	sort.Slice(found, func(i, j int) bool {
		if !found[i].at.Equal(found[j].at) {
			return found[i].at.After(found[j].at)
		}
		return found[i].name < found[j].name
	})
	for i := keep; i < len(found); i++ {
		_ = os.Remove(filepath.Join(c.dir, found[i].name))
		if suffix == ".gz" && prefix == "result-" {
			_ = os.Remove(filepath.Join(c.dir, strings.TrimSuffix(found[i].name, ".gz")+".json"))
		}
	}
}

// resultStatus is what the cache keeps beside the result of a finished job.
type resultStatus struct {
	JobID      string `json:"job_id"`
	Revision   string `json:"revision"`
	Bytes      uint64 `json:"bytes"`
	SHA256     string `json:"sha256"`
	FilesDone  uint32 `json:"files_done"`
	FilesTotal uint32 `json:"files_total"`
	Reused     uint32 `json:"files_reused"`
}

func resultName(jobID string) string { return "result-" + jobID + ".gz" }
func statusName(jobID string) string { return "result-" + jobID + ".json" }

// saveResult keeps the compressed result of a finished job and prunes older ones.
func (c *cache) saveResult(status resultStatus, packed []byte) bool {
	described, err := json.Marshal(status)
	if err != nil || !c.write(resultName(status.JobID), packed) || !c.write(statusName(status.JobID), described) {
		c.dropResult(status.JobID)
		return false
	}
	c.keepNewest("result-", ".gz", keptResults)
	pruneCache(c.root, maxCacheBytes, c.dir, resultName(status.JobID), statusName(status.JobID))
	return true
}

// loadStatus reads the status of a finished job whose result the cache still holds whole.
func (c *cache) loadStatus(jobID string) (resultStatus, bool) {
	var status resultStatus
	data, err := os.ReadFile(filepath.Join(c.dir, statusName(jobID)))
	if err != nil || json.Unmarshal(data, &status) != nil || status.JobID != jobID {
		return status, false
	}
	info, err := os.Stat(filepath.Join(c.dir, resultName(jobID)))
	if err != nil || uint64(info.Size()) != status.Bytes {
		return status, false
	}
	return status, true
}

// readResult reads a part of the compressed result of a finished job.
func (c *cache) readResult(jobID string, offset, length uint64) ([]byte, error) {
	file, err := os.Open(filepath.Join(c.dir, resultName(jobID)))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if offset >= uint64(info.Size()) || length == 0 {
		return nil, nil
	}
	part := make([]byte, min(length, uint64(info.Size())-offset))
	if _, err := io.ReadFull(io.NewSectionReader(file, int64(offset), int64(len(part))), part); err != nil {
		return nil, err
	}
	return part, nil
}

func (c *cache) dropResult(jobID string) {
	_ = os.Remove(filepath.Join(c.dir, resultName(jobID)))
	_ = os.Remove(filepath.Join(c.dir, statusName(jobID)))
}

// pruneCache bounds the size of the whole cache. It removes the oldest results first, then the
// oldest file records, and then the facts of the checkouts that were scanned longest ago. It
// keeps the facts of the checkout that was just scanned, and the files that the caller names.
func pruneCache(root string, most int64, keep string, keepNames ...string) {
	type aged struct {
		path string
		size int64
		at   time.Time
		rank int
	}
	var found []aged
	var total int64
	checkouts, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, checkout := range checkouts {
		if !checkout.IsDir() {
			continue
		}
		dir := filepath.Join(root, checkout.Name())
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			info, err := entry.Info()
			if err != nil || entry.IsDir() {
				continue
			}
			total += info.Size()
			rank := 2
			switch {
			case strings.HasPrefix(entry.Name(), "result-"):
				rank = 0
			case strings.HasPrefix(entry.Name(), "records-"):
				rank = 1
			}
			if dir == keep && (rank == 2 || slices.Contains(keepNames, entry.Name())) {
				continue
			}
			found = append(found, aged{filepath.Join(dir, entry.Name()), info.Size(), info.ModTime(), rank})
		}
	}
	if total <= most {
		return
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].rank != found[j].rank {
			return found[i].rank < found[j].rank
		}
		if !found[i].at.Equal(found[j].at) {
			return found[i].at.Before(found[j].at)
		}
		return found[i].path < found[j].path
	})
	for _, file := range found {
		if total <= most {
			break
		}
		if os.Remove(file.path) == nil {
			total -= file.size
		}
	}
	for _, checkout := range checkouts {
		// A folder that lost all of its files is removed. Remove fails on a folder that holds one.
		_ = os.Remove(filepath.Join(root, checkout.Name()))
	}
}
