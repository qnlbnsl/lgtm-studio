// Package debuglog implements temporary development diagnostics without a product dependency.
package debuglog

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"

	debugv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/debug/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

const RecordLimit = 16 << 10
const BatchBytes = 256 << 10
const BatchRecords = 64
const QueueBytes = 8 << 20
const QueueRecords = 10000
const InputBytes = 256 << 10
const MaxProcesses = 4096

var components = []string{"", "desktop", "renderer", "server", "runner", "adapter", "agent", "database", "vault", "editor", "supervisor", "forwarder"}

type Limits struct {
	FileBytes, SessionBytes, TotalBytes int64
	Rotations, Sessions                 int
	Retention                           time.Duration
}

func DefaultLimits() Limits { return Limits{10 << 20, 256 << 20, 2 << 30, 5, 64, 7 * 24 * time.Hour} }

type seqRange struct{ first, last uint64 }
type processKey struct {
	sender           string
	session, process [16]byte
}
type processEntry struct {
	key    processKey
	used   int64
	ranges [32]seqRange
	count  int
}
type diskFile struct {
	path, session, component string
	size                     int64
	modified                 time.Time
	active                   bool
}
type senderState struct {
	token    [32]byte
	requests chan struct{}
	bucket   int64
	window   time.Time
}
type CollectorStats struct {
	Processes, MaxRanges, DuplicateBytes, Sessions int
	DiskBytes                                      int64
}

// Collector serializes durable appends. Eight bounded request slots bound waiting bodies.
// The fixed duplicate array, including range storage, never grows with process churn.
type Collector struct {
	mu        sync.Mutex
	dir       string
	root      *os.Root
	limits    Limits
	senders   map[string]*senderState
	slots     chan struct{}
	entries   [MaxProcesses]processEntry
	indexes   map[processKey]int
	files     map[string]*diskFile
	sessions  map[string]bool
	now       func() time.Time
	failSync  bool // Test fault at the durability boundary.
	done      chan struct{}
	closeOnce sync.Once
}

func NewCollector(dir string, credentials map[string]string, l Limits) (*Collector, error) {
	if len(credentials) == 0 || len(credentials) > 16 || l.FileBytes <= 0 || l.FileBytes > 10<<20 || l.SessionBytes <= 0 || l.SessionBytes > 256<<20 || l.TotalBytes <= 0 || l.TotalBytes > 2<<30 || l.Rotations < 0 || l.Rotations > 5 || l.Sessions < 1 || l.Sessions > 64 || l.Retention <= 0 {
		return nil, errors.New("invalid collector limits")
	}
	// Keep a bounded status-file allowance inside the configured global cap.
	// This allowance is unavailable to sender records, including on a full disk.
	l.TotalBytes -= min(int64(16<<10), l.TotalBytes/16)
	if e := privateDirectory(dir); e != nil {
		return nil, e
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return nil, e
	}
	c := &Collector{dir: dir, root: root, limits: l, senders: make(map[string]*senderState), slots: make(chan struct{}, 8), indexes: make(map[processKey]int), files: make(map[string]*diskFile), sessions: make(map[string]bool), now: time.Now, done: make(chan struct{})}
	for name, token := range credentials {
		if !safeSender(name) || token == "" {
			root.Close()
			return nil, errors.New("invalid credential identity")
		}
		c.senders[name] = &senderState{token: sha256.Sum256([]byte(token)), requests: make(chan struct{}, 2)}
	}
	e = filepath.WalkDir(dir, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("symlink in collector directory")
		}
		if path == dir {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		parts := strings.Split(rel, string(os.PathSeparator))
		if d.IsDir() {
			if len(parts) > 2 {
				return errors.New("unexpected directory")
			}
			if len(parts) == 1 && !safeSender(parts[0]) {
				return errors.New("invalid sender directory")
			}
			if len(parts) == 2 {
				if !validID(parts[1]) {
					return errors.New("invalid session directory")
				}
				c.sessions[rel] = true
				if len(c.sessions) > l.Sessions {
					return errors.New("session limit")
				}
			}
			return nil
		}
		if len(parts) != 3 || len(c.files) >= 4224 {
			return errors.New("unexpected collector file")
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		name := parts[2]
		comp := strings.Split(name, ".")[0]
		if !validComponent(comp) || !strings.HasSuffix(name, ".jsonl") {
			return errors.New("unexpected collector file")
		}
		c.files[rel] = &diskFile{rel, filepath.Join(parts[0], parts[1]), comp, info.Size(), info.ModTime(), name == comp+".jsonl"}
		return nil
	})
	if e != nil {
		root.Close()
		return nil, e
	}
	// A crash may leave one unacknowledged partial line. Seal that segment
	// before the next append so a new durable record always starts a new line.
	for _, f := range c.files {
		if !f.active || f.size == 0 {
			continue
		}
		file, err := c.root.OpenFile(f.path, os.O_RDONLY|noFollow, 0)
		if err != nil {
			root.Close()
			return nil, err
		}
		var last [1]byte
		_, err = file.ReadAt(last[:], f.size-1)
		file.Close()
		if err != nil {
			root.Close()
			return nil, err
		}
		if last[0] != '\n' {
			if err = c.rotate(f); err != nil {
				root.Close()
				return nil, err
			}
		}
	}
	// A crash between rename and pruning can also leave one extra closed segment.
	groups := make(map[string][]*diskFile)
	for _, f := range c.files {
		if !f.active {
			key := f.session + "/" + f.component
			groups[key] = append(groups[key], f)
		}
	}
	for _, files := range groups {
		sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
		for len(files) > l.Rotations {
			c.removeFile(files[0])
			files = files[1:]
		}
	}
	if c.diskBytes("") > l.TotalBytes {
		root.Close()
		return nil, errors.New("existing storage exceeds cap")
	}
	go func() {
		timer := time.NewTicker(30 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-timer.C:
				c.Expire()
			case <-c.done:
				return
			}
		}
	}()
	return c, nil
}
func safeSender(s string) bool {
	if len(s) < 1 || len(s) > 32 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
func validID(s string) bool {
	if len(s) != 32 {
		return false
	}
	_, e := hex.DecodeString(s)
	return e == nil && s == strings.ToLower(s)
}
func validComponent(s string) bool {
	for _, v := range components[1:] {
		if s == v {
			return true
		}
	}
	return false
}
func privateDirectory(path string) error {
	absolute, e := filepath.Abs(path)
	if e != nil {
		return e
	}
	cur := filepath.VolumeName(absolute) + string(os.PathSeparator)
	for _, part := range strings.Split(strings.TrimPrefix(absolute, cur), string(os.PathSeparator)) {
		cur = filepath.Join(cur, part)
		info, e := os.Lstat(cur)
		if os.IsNotExist(e) {
			if e = platform.Mkdir(cur); e != nil {
				return e
			}
			continue
		}
		if e != nil {
			return e
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("unsafe directory")
		}
	}
	info, e := os.Stat(path)
	if e != nil {
		return e
	}
	if !platform.PrivatePath(absolute, info) {
		return errors.New("directory must be owner-only")
	}
	return nil
}
func (c *Collector) Close() {
	c.closeOnce.Do(func() { close(c.done); c.mu.Lock(); defer c.mu.Unlock(); c.root.Close() })
}
func (c *Collector) Stats() CollectorStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := CollectorStats{Processes: len(c.indexes), DuplicateBytes: MaxProcesses * 896, Sessions: len(c.sessions), DiskBytes: c.diskBytes("")}
	for _, i := range c.indexes {
		s.MaxRanges = max(s.MaxRanges, c.entries[i].count)
	}
	return s
}
func (c *Collector) Expire() { c.mu.Lock(); defer c.mu.Unlock(); c.expireEntries(); c.prune(0, "") }
func (c *Collector) expireEntries() {
	cut := c.now().Add(-10 * time.Minute).UnixNano()
	for k, i := range c.indexes {
		if c.entries[i].used <= cut {
			delete(c.indexes, k)
			c.entries[i] = processEntry{}
		}
	}
}
func (c *Collector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/health" && r.Method == "GET" {
		w.WriteHeader(204)
		return
	}
	if r.URL.Path != "/v1/records" || r.Method != "POST" {
		http.NotFound(w, r)
		return
	}
	sum := sha256.Sum256([]byte(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")))
	sender := ""
	var state *senderState
	for name, s := range c.senders {
		if subtle.ConstantTimeCompare(sum[:], s.token[:]) == 1 && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			sender, state = name, s
		}
	}
	if state == nil {
		http.Error(w, "unauthorized", 401)
		return
	}
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	default:
		http.Error(w, "throttled", 429)
		return
	}
	select {
	case state.requests <- struct{}{}:
		defer func() { <-state.requests }()
	default:
		http.Error(w, "throttled", 429)
		return
	}
	// One bounded body, one decoded record at a time, and a bounded acknowledgement
	// fit below 512 kibibytes per slot. A capacity hint avoids growth copies.
	body := bytes.NewBuffer(make([]byte, 0, BatchBytes+1))
	n, e := io.Copy(body, io.LimitReader(r.Body, BatchBytes+1))
	if e != nil || n > BatchBytes {
		http.Error(w, "invalid-schema", 400)
		return
	}
	data := body.Bytes()
	count := 0
	if e = eachRecord(data, func(rec *debugv1.DebugRecord, line []byte) error {
		count++
		if count > 64 {
			return errors.New("batch limit")
		}
		return nil
	}); e != nil || count == 0 {
		http.Error(w, "invalid-schema", 400)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if now.Sub(state.window) >= time.Second {
		state.window = now
		state.bucket = 0
	}
	if state.bucket+n > 1<<20 {
		http.Error(w, "throttled", 429)
		return
	}
	state.bucket += n
	ack := &debugv1.DebugAck{}
	err := eachRecord(data, func(rec *debugv1.DebugRecord, line []byte) error {
		session := filepath.Join(sender, rec.SessionId)
		if e := c.admitSession(session); e != nil {
			return e
		}
		key := keyFor(sender, rec)
		entry, e := c.entry(key)
		if e != nil {
			return e
		}
		entry.used = now.UnixNano()
		if contains(entry, rec.Sequence) {
			ack.Ranges = append(ack.Ranges, &debugv1.DurableRange{SessionId: rec.SessionId, ProcessInstance: rec.ProcessInstance, First: rec.Sequence, Last: rec.Sequence})
			return nil
		}
		// Received-at is collector metadata outside the DebugRecord envelope.
		received, _ := json.Marshal(now.UTC().Format(time.RFC3339Nano))
		stored := make([]byte, 0, len(line)+64)
		stored = append(stored, line[:len(line)-1]...)
		stored = append(stored, `,"receivedAt":`...)
		stored = append(stored, received...)
		stored = append(stored, '}', '\n')
		comp := components[int(rec.Component)]
		if e = c.append(session, comp, stored); e != nil {
			return e
		}
		addRange(entry, rec.Sequence)
		ack.Ranges = append(ack.Ranges, &debugv1.DurableRange{SessionId: rec.SessionId, ProcessInstance: rec.ProcessInstance, First: rec.Sequence, Last: rec.Sequence})
		return nil
	})
	if err != nil {
		code := 507
		if errors.Is(err, errThrottled) {
			code = 429
		}
		http.Error(w, http.StatusText(code), code)
		return
	}
	out, e := protojson.Marshal(ack)
	if e != nil {
		http.Error(w, "invalid-schema", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(out)
}
func eachRecord(data []byte, f func(*debugv1.DebugRecord, []byte) error) error {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, RecordLimit), RecordLimit+1)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 || len(line)+1 > RecordLimit {
			return errors.New("record limit")
		}
		rec := new(debugv1.DebugRecord)
		if e := protojson.Unmarshal(line, rec); e != nil {
			return e
		}
		if e := validateRecord(rec); e != nil {
			return e
		}
		if e := f(rec, line); e != nil {
			return e
		}
	}
	return scanner.Err()
}
func validateRecord(r *debugv1.DebugRecord) error {
	if r.SchemaVersion != 1 || !validID(r.SessionId) || !validID(r.ProcessInstance) || !validID(r.MessageId) || r.Sequence == 0 || int(r.Component) < 1 || int(r.Component) >= len(components) || r.Level < 1 || r.Level > 5 || r.Stream < 1 || r.Stream > 4 {
		return errors.New("invalid envelope")
	}
	if _, e := time.Parse(time.RFC3339Nano, r.Time); e != nil {
		return errors.New("invalid time")
	}
	return nil
}
func keyFor(sender string, r *debugv1.DebugRecord) processKey {
	k := processKey{sender: sender}
	s, _ := hex.DecodeString(r.SessionId)
	p, _ := hex.DecodeString(r.ProcessInstance)
	copy(k.session[:], s)
	copy(k.process[:], p)
	return k
}

var errThrottled = errors.New("throttled")

func (c *Collector) entry(k processKey) (*processEntry, error) {
	if i, ok := c.indexes[k]; ok && c.entries[i].used > c.now().Add(-10*time.Minute).UnixNano() {
		return &c.entries[i], nil
	}
	c.expireEntries()
	senderCount, sessionCount := 0, 0
	old := -1
	oldTime := int64(1<<63 - 1)
	for key, i := range c.indexes {
		if key.sender == k.sender {
			senderCount++
		}
		if key.sender == k.sender && key.session == k.session {
			sessionCount++
		}
		_ = i
	}
	for key, i := range c.indexes {
		eligible := true
		if sessionCount >= 256 {
			eligible = key.sender == k.sender && key.session == k.session
		} else if senderCount >= 512 {
			eligible = key.sender == k.sender
		}
		if eligible && c.entries[i].used < oldTime {
			old, oldTime = i, c.entries[i].used
		}
	}
	slot := -1
	if len(c.indexes) >= MaxProcesses || senderCount >= 512 || sessionCount >= 256 {
		if old < 0 {
			return nil, errThrottled
		}
		delete(c.indexes, c.entries[old].key)
		slot = old
	} else {
		for i := range c.entries {
			if c.entries[i].used == 0 {
				slot = i
				break
			}
		}
	}
	if slot < 0 {
		return nil, errThrottled
	}
	c.entries[slot] = processEntry{key: k, used: c.now().UnixNano()}
	c.indexes[k] = slot
	return &c.entries[slot], nil
}
func contains(e *processEntry, n uint64) bool {
	for _, r := range e.ranges[:e.count] {
		if n >= r.first && n <= r.last {
			return true
		}
	}
	return false
}
func addRange(e *processEntry, n uint64) {
	for i := 0; i < e.count; i++ {
		r := &e.ranges[i]
		if n == r.last+1 && r.last != ^uint64(0) {
			r.last = n
			coalesce(e)
			return
		}
		if n+1 == r.first && n != ^uint64(0) {
			r.first = n
			coalesce(e)
			return
		}
	}
	if e.count == 32 {
		copy(e.ranges[:], e.ranges[1:])
		e.count--
	}
	e.ranges[e.count] = seqRange{n, n}
	e.count++
}
func coalesce(e *processEntry) {
	for i := 0; i < e.count; i++ {
		for j := i + 1; j < e.count; j++ {
			a, b := e.ranges[i], e.ranges[j]
			if a.first <= b.last+1 && b.first <= a.last+1 {
				e.ranges[i] = seqRange{min(a.first, b.first), max(a.last, b.last)}
				copy(e.ranges[j:], e.ranges[j+1:e.count])
				e.count--
				j--
			}
		}
	}
}
func (c *Collector) admitSession(s string) error {
	if c.sessions[s] {
		return nil
	}
	c.prune(0, s)
	if len(c.sessions) >= c.limits.Sessions {
		return errThrottled
	}
	for _, path := range []string{filepath.Dir(s), s} {
		if info, e := c.root.Lstat(path); e == nil {
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !platform.PrivatePath(filepath.Join(c.dir, path), info) {
				return errors.New("unsafe directory")
			}
		} else if os.IsNotExist(e) {
			if e = c.root.Mkdir(path, 0700); e != nil {
				return e
			}
		} else {
			return e
		}
	}
	c.sessions[s] = true
	return nil
}
func (c *Collector) diskBytes(session string) int64 {
	var n int64
	for _, f := range c.files {
		if session == "" || f.session == session {
			n += f.size
		}
	}
	return n
}
func (c *Collector) clearSessionState(session string) {
	parts := strings.Split(session, string(os.PathSeparator))
	if len(parts) != 2 {
		return
	}
	s, _ := hex.DecodeString(parts[1])
	var id [16]byte
	copy(id[:], s)
	for k, i := range c.indexes {
		if k.sender == parts[0] && k.session == id {
			delete(c.indexes, k)
			c.entries[i] = processEntry{}
		}
	}
}
func (c *Collector) removeFile(f *diskFile) {
	if e := c.root.Remove(f.path); e != nil && !os.IsNotExist(e) {
		return
	}
	delete(c.files, f.path)
	c.clearSessionState(f.session)
	for _, other := range c.files {
		if other.session == f.session {
			return
		}
	}
	delete(c.sessions, f.session)
	_ = c.root.Remove(f.session)
}
func (c *Collector) prune(needed int64, session string) {
	files := make([]*diskFile, 0, len(c.files))
	for _, f := range c.files {
		files = append(files, f)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modified.Before(files[j].modified) })
	for _, f := range files {
		expired := c.now().Sub(f.modified) > c.limits.Retention
		over := c.diskBytes("")+needed > c.limits.TotalBytes || session != "" && c.diskBytes(session)+needed > c.limits.SessionBytes
		if expired || (!f.active && over && (c.diskBytes("")+needed > c.limits.TotalBytes || f.session == session)) {
			c.removeFile(f)
		}
	}
}
func (c *Collector) append(session, comp string, data []byte) error {
	path := filepath.Join(session, comp+".jsonl")
	f := c.files[path]
	if f != nil && (!f.active || f.size+int64(len(data)) > c.limits.FileBytes) {
		if e := c.rotate(f); e != nil {
			return e
		}
		f = nil
	}
	if int64(len(data)) > c.limits.FileBytes {
		return errors.New("full-storage")
	}
	c.prune(int64(len(data)), session)
	f = c.files[path]
	if c.diskBytes("")+int64(len(data)) > c.limits.TotalBytes || c.diskBytes(session)+int64(len(data)) > c.limits.SessionBytes {
		return errors.New("full-storage")
	}
	// Root contains all access. Every parent and leaf is checked on each append.
	for _, p := range []string{filepath.Dir(session), session, path} {
		info, e := c.root.Lstat(p)
		if e == nil && info.Mode()&os.ModeSymlink != 0 {
			return errors.New("unsafe path")
		}
		if e != nil && !os.IsNotExist(e) {
			return e
		}
	}
	file, e := openSafeAppend(c.root, path)
	if e != nil {
		return e
	}
	if f == nil {
		f = &diskFile{path, session, comp, 0, c.now(), true}
		c.files[path] = f
	}
	n, err := file.Write(data)
	f.size += int64(n)
	f.modified = c.now()
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = file.Sync()
	}
	if c.failSync {
		err = errors.New("injected sync failure")
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		f.active = false
		_ = c.rotate(f)
		return err
	}
	return nil
}
func (c *Collector) rotate(f *diskFile) error {
	// The nanosecond segment is monotonic even across process restarts and clock rollback.
	segment := uint64(c.now().UnixNano())
	for _, other := range c.files {
		if other.session == f.session && other.component == f.component && !other.active {
			var n uint64
			fmt.Sscanf(filepath.Base(other.path), f.component+".%d.jsonl", &n)
			if n >= segment {
				segment = n + 1
			}
		}
	}
	target := filepath.Join(f.session, fmt.Sprintf("%s.%020d.jsonl", f.component, segment))
	if e := c.root.Rename(f.path, target); e != nil {
		return e
	}
	delete(c.files, f.path)
	f.path, f.active = target, false
	c.files[target] = f
	closed := []*diskFile{}
	for _, other := range c.files {
		if other.session == f.session && other.component == f.component && !other.active {
			closed = append(closed, other)
		}
	}
	sort.Slice(closed, func(i, j int) bool { return closed[i].path < closed[j].path })
	for len(closed) > c.limits.Rotations {
		c.removeFile(closed[0])
		closed = closed[1:]
	}
	return nil
}
