package debuglog

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"

	debugv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/debug/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

// ReadCredential accepts only a private regular file, never a symlink or an argument value.
func ReadCredential(path string) (string, error) {
	file, e := platform.Open(path, os.O_RDONLY, 0)
	if e != nil {
		return "", errors.New("credential file unavailable")
	}
	defer file.Close()
	info, e := file.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() > 16384 || !platform.Private(file, info) {
		return "", errors.New("credential file must be a private regular file")
	}
	b, e := io.ReadAll(io.LimitReader(file, 16385))
	if e != nil || len(b) > 16384 {
		return "", errors.New("credential file unreadable")
	}
	value := strings.TrimSpace(string(b))
	if value == "" {
		return "", errors.New("credential file empty")
	}
	return value, nil
}

// ReadMaskValue reads a value that is only screened out of shipped output, such as a
// database password file the deployment shares between containers by group. Unlike
// ReadCredential it accepts any owner and group-readable modes, because the value is
// never sent anywhere; it still refuses links, devices and oversized files.
func ReadMaskValue(path string) (string, error) {
	file, e := platform.Open(path, os.O_RDONLY, 0)
	if e != nil {
		return "", errors.New("screening file unavailable")
	}
	defer file.Close()
	info, e := file.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() > 16384 {
		return "", errors.New("screening file must be a regular file")
	}
	b, e := io.ReadAll(io.LimitReader(file, 16385))
	if e != nil || len(b) > 16384 {
		return "", errors.New("screening file unreadable")
	}
	value := strings.TrimSpace(string(b))
	if value == "" {
		return "", errors.New("screening file empty")
	}
	return value, nil
}

type Pairing struct{ Destination, Pin, Credential string }

func WritePairing(path, destination, pin, token string) error {
	data, err := json.Marshal(Pairing{destination, pin, token})
	if err != nil || len(data) > 16384 {
		return errors.New("invalid pairing data")
	}
	return writePrivate(path, data)
}

func (cfg *HelperConfig) pair() (string, error) {
	if cfg.PairingFile == "" {
		return ReadCredential(cfg.CredentialFile)
	}
	raw, err := ReadCredential(cfg.PairingFile)
	if err != nil {
		return "", err
	}
	var p Pairing
	if json.Unmarshal([]byte(raw), &p) != nil || p.Credential == "" || p.Pin == "" || p.Destination != cfg.Destination {
		return "", errors.New("select the pairing file for this exact address")
	}
	cfg.Pin = p.Pin
	return p.Credential, nil
}

type HelperConfig struct {
	View                                                                     bool
	PairingFile                                                              string
	Destination, Pin, CredentialFile, SecretFile, Session, Generation, Build string
	Public                                                                   bool
}
type viewRecord struct {
	Time    string `json:"time"`
	Source  string `json:"source"`
	Level   string `json:"level"`
	Message string `json:"message"`
}
type HelperStatus struct {
	View        []viewRecord `json:"view,omitempty"`
	Skipped     uint64       `json:"skipped,omitempty"`
	State       string       `json:"state"`
	Error       string       `json:"error,omitempty"`
	Stats       ForwardStats `json:"stats"`
	Consumed    [2]uint64    `json:"consumed"`
	NotAttached string       `json:"notAttached"`
}

// RunHelper consumes private, bounded pipe frames. A separate goroutine sends
// records, so stalled network requests never prevent input admission.
func RunHelper(ctx context.Context, cfg HelperConfig, input io.Reader, status io.Writer) error {
	f := NewForwarder(cfg.Session, cfg.Build)
	f.localOnly = cfg.View && cfg.Destination == ""
	var credential string
	var client *http.Client
	var e error
	if !f.localOnly {
		credential, e = cfg.pair()
		if e != nil {
			return e
		}
		client, e = PinnedRunner(cfg.Destination, cfg.Pin, cfg.Public)
		if e != nil {
			return e
		}
		resolveCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_, e = Destination(resolveCtx, cfg.Destination, cfg.Public)
		cancel()
		if e != nil {
			return e
		}
		f.Register([]string{credential})
	}
	// Keep display traffic bounded separately from delivery and never retry it.
	var previewMu sync.Mutex
	var preview []viewRecord
	var size int
	var skipped uint64
	if cfg.View {
		f.view = func(r *debugv1.DebugRecord) {
			previewMu.Lock()
			defer previewMu.Unlock()
			if len(preview) >= 200 || size+len(r.Message) > 128<<10 {
				skipped++
				return
			}
			size += len(r.Message)
			preview = append(preview, viewRecord{r.Time, strings.ToLower(strings.TrimPrefix(r.Component.String(), "COMPONENT_")), strings.ToLower(strings.TrimPrefix(r.Level.String(), "LEVEL_")), strings.Clone(r.Message)})
		}
	}
	if cfg.SecretFile != "" {
		secret, err := ReadMaskValue(cfg.SecretFile)
		if err != nil {
			return errors.New("development password screening unavailable")
		}
		f.Register([]string{secret})
	}
	var mu sync.Mutex
	state := "Connecting"
	if f.localOnly {
		state = "Local only"
	}
	connectionError := ""
	var consumed [2]uint64
	done := make(chan struct{})
	inputDone := done
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(input)
		scanner.Buffer(make([]byte, InputBytes), InputBytes)
		for scanner.Scan() {
			line := scanner.Bytes()
			var in Input
			if json.Unmarshal(line, &in) != nil {
				continue
			}
			if in.Generation != cfg.Generation {
				continue
			}
			if in.MessageBase64 != "" {
				decoded, err := base64.StdEncoding.DecodeString(in.MessageBase64)
				if err != nil || len(decoded) > 128<<10 {
					f.mu.Lock()
					f.disable()
					f.mu.Unlock()
					continue
				}
				in.Message = string(decoded)
				in.MessageBase64 = ""
			}
			if in.Revoke {
				f.Revoke()
				return
			}
			if in.SecretFile != "" {
				f.Capture(Input{InputDrops: in.InputDrops, InputDropBytes: in.InputDropBytes})
				secret, err := ReadMaskValue(in.SecretFile)
				if in.SecretFile != cfg.SecretFile || err != nil {
					f.mu.Lock()
					f.disable()
					f.mu.Unlock()
				} else {
					f.Register([]string{secret})
				}
			} else {
				f.Capture(in)
			}
			index := 0
			if in.Component == "renderer" {
				index = 1
			}
			mu.Lock()
			consumed[index] += uint64(len(line) + 1)
			mu.Unlock()
		}
		f.FlushSources()
		f.Revoke()
	}()
	encodeStatus := func() {
		mu.Lock()
		s := HelperStatus{State: state, Error: connectionError, Stats: f.Stats(), Consumed: consumed, NotAttached: "server, runner, adapter, agent, database, vault, editor"}
		mu.Unlock()
		if s.Stats.Disabled {
			s.State = "Unavailable"
			s.Error = "screening unavailable"
		}
		if s.State != "Unavailable" && s.Stats.Drops.Capacity.Fragments+s.Stats.Drops.Age.Fragments+s.Stats.InputChunks > 0 {
			s.State = "Dropping records"
		}
		if cfg.View {
			previewMu.Lock()
			s.View, s.Skipped = preview, skipped
			preview = nil
			size = 0
			previewMu.Unlock()
		}
		_ = json.NewEncoder(status).Encode(s)
	}
	// Refresh the viewer and pipe credits even during a stalled remote request.
	if cfg.View {
		stop, exited := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(exited)
			refresh := time.NewTicker(200 * time.Millisecond)
			defer refresh.Stop()
			for {
				select {
				case <-refresh.C:
					encodeStatus()
				case <-stop:
					return
				}
			}
		}()
		defer func() { close(stop); <-exited; encodeStatus() }()
	}
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	retry := time.Second
	next := time.Time{}
	stopping := false
	stopAt := time.Time{}
	summaryNeeded := false
	cancelled := ctx.Done()
	for {
		select {
		case <-cancelled:
			cancelled = nil
			if !stopping {
				f.Revoke()
				stopping = true
				stopAt = time.Now().Add(1500 * time.Millisecond)
			}
		case <-done:
			if !stopping {
				stopping = true
				stopAt = time.Now().Add(1500 * time.Millisecond)
			}
			done = nil
		case <-ticker.C:
		}
		now := time.Now()
		f.Expire(now)
		if !cfg.View {
			encodeStatus()
		}
		if stopping && (f.Stats().Records == 0 || !now.Before(stopAt)) {
			f.Discard()
			if !cfg.View {
				encodeStatus()
			}
			return nil
		}
		if f.localOnly || now.Before(next) {
			continue
		}
		batch := f.Batch(now)
		if len(batch) == 0 {
			continue
		}
		deadline := now.Add(5 * time.Second)
		if stopping && stopAt.Before(deadline) {
			deadline = stopAt
		}
		cancelInput := inputDone
		if stopping {
			cancelInput = nil
		}
		err := sendBatch(ctx, cfg, f, client, credential, batch, cancelInput, deadline)

		mu.Lock()
		if err != nil {
			state = "Reconnecting"
			connectionError = "collector connection failed"
			if strings.Contains(err.Error(), "pin mismatch") {
				state = "Unavailable"
				connectionError = "certificate pin mismatch"
			}
			summaryNeeded = true
			next = time.Now().Add(min(5*time.Second, retry+time.Duration(rand.IntN(250))*time.Millisecond))
			retry = min(5*time.Second, retry*2)
		} else {
			state = "Connected"
			connectionError = ""
			next = time.Time{}
			retry = time.Second
			if summaryNeeded {
				summaryNeeded = false
				f.Summary()
			}
		}
		mu.Unlock()
	}
}

// sendBatch shares the pinned transport and exact acknowledgement checks between
// the desktop helper and temporary in-process producers.
func sendBatch(ctx context.Context, cfg HelperConfig, f *Forwarder, client *http.Client, credential string, batch []*Queued, inputDone <-chan struct{}, stopAt time.Time) error {
	now := time.Now()
	// MultiReader retains references to queued encoded records, without a retry copy.
	readers := make([]io.Reader, 0, len(batch))
	length := int64(0)
	deadline := now.Add(5 * time.Second)
	if stopAt.Before(deadline) {
		deadline = stopAt
	}
	for _, q := range batch {
		readers = append(readers, bytes.NewReader(q.Encoded))
		length += int64(len(q.Encoded))
		expiry := q.created.Add(60 * time.Second)
		if expiry.Before(deadline) {
			deadline = expiry
		}
	}
	sendCtx, sendCancel := context.WithDeadline(context.Background(), deadline)
	if inputDone != nil {
		// End a stalled request as soon as the parent closes its private pipe.
		// The following bounded shutdown pass may still flush a healthy collector.
		go func() {
			select {
			case <-inputDone:
				sendCancel()
			case <-ctx.Done():
				sendCancel()
			case <-sendCtx.Done():
			}
		}()
	}
	req, _ := http.NewRequestWithContext(sendCtx, "POST", "https://"+cfg.Destination+"/v1/records", io.MultiReader(readers...))
	req.ContentLength = length
	req.Header.Set("Authorization", "Bearer "+credential)
	req.Header.Set("Content-Type", "application/x-ndjson")
	resp, err := client.Do(req)
	if err == nil {
		if resp.StatusCode != 200 {
			err = errors.New(http.StatusText(resp.StatusCode))
		} else {
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, 16385))
			var ack debugv1.DebugAck
			if readErr != nil || len(body) > 16384 || protojson.Unmarshal(body, &ack) != nil || len(ack.Ranges) > 64 {
				err = errors.New("invalid collector acknowledgement")
			} else {
				// Accept only ranges represented by this request, never arbitrary queue records.
				for _, r := range ack.Ranges {
					if r.First > r.Last {
						err = errors.New("invalid collector range")
						break
					}
					for n := r.First; ; n++ {
						found := false
						for _, q := range batch {
							v := q.Record
							if v.SessionId == r.SessionId && v.ProcessInstance == r.ProcessInstance && v.Sequence == n {
								found = true
								break
							}
						}
						if !found {
							err = errors.New("unrequested collector range")
							break
						}
						if n == r.Last {
							break
						}
					}
					if err != nil {
						break
					}
				}
				if err == nil {
					f.Accept(&ack)
				}
			}
		}
		resp.Body.Close()
	}
	sendCancel()
	f.ReleaseBatch(batch)
	return err
}
