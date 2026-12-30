// Package designroom holds a single durable drawing for each checkout file.
package designroom

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
)

// The first record is a complete Yjs checkpoint. Later records contain an
// update, or the two sides of a guarded save. The intent bridges a crash
// between replacing the checkout file and recording the new disk digest.
type record struct {
	Generation string   `json:",omitempty"`
	Snapshot   []byte   `json:",omitempty"`
	Versions   [][]byte `json:",omitempty"`
	Update     []byte   `json:",omitempty"`
	Version    []byte   `json:",omitempty"`
	Saving     []byte   `json:",omitempty"`
	Disk       []byte   `json:",omitempty"`
	Revision   uint64   `json:",omitempty"`
	Saved      uint64   `json:",omitempty"`
}

type journal struct {
	dir             string
	generation      string
	disk, head      []byte
	versions        map[[32]byte]bool
	revision, saved uint64
	records, growth int
}

func generationID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func encoded(r record) []byte {
	data, _ := json.Marshal(r)
	sum := sha256.Sum256(data)
	buf := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	buf = append(buf, sum[:]...)
	return append(buf, data...)
}

func nextRecord(f io.Reader) (record, error) {
	var header [36]byte
	var r record
	if _, err := io.ReadFull(f, header[:]); err != nil {
		return r, err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size == 0 || size > 96<<20 {
		return r, io.ErrUnexpectedEOF
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(f, data); err != nil {
		return r, err
	}
	if sha256.Sum256(data) != [32]byte(header[4:]) || json.Unmarshal(data, &r) != nil {
		return r, io.ErrUnexpectedEOF
	}
	return r, nil
}

func (j *journal) apply(r record) {
	if len(r.Snapshot) > 0 {
		j.generation = r.Generation
		j.versions = make(map[[32]byte]bool)
		j.revision = r.Revision
		for _, v := range r.Versions {
			j.versions[[32]byte(v)] = true
		}
	}
	if len(r.Update) > 0 {
		j.revision++
		j.growth += len(r.Update)
	}
	if len(r.Version) > 0 {
		j.versions[[32]byte(r.Version)] = true
		j.head = r.Version
	}
	if len(r.Disk) > 0 {
		j.disk = r.Disk
		j.saved = r.Saved
		j.versions[[32]byte(j.disk)] = true
		if j.revision == j.saved || j.head == nil {
			j.head = j.disk
		}
	}
	j.records++
}

func (j *journal) append(r record) error {
	f, err := os.OpenFile(filepath.Join(j.dir, "current"), os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err = f.Write(encoded(r)); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	j.apply(r)
	return nil
}

func (j *journal) checkpoint(snapshot []byte) error {
	r := record{Generation: j.generation, Disk: j.disk, Revision: j.revision, Saved: j.saved, Snapshot: snapshot, Version: j.head}
	for key := range j.versions {
		r.Versions = append(r.Versions, key[:])
	}
	if err := state.WriteAtomic(j.dir, "current", encoded(r)); err != nil {
		return err
	}
	j.records, j.growth = 0, 0
	j.apply(r)
	return nil
}

func (j *journal) recover(disk []byte) ([][]byte, error) {
	f, err := os.OpenFile(filepath.Join(j.dir, "current"), os.O_RDWR, 0600)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var updates [][]byte
	var intent record
	for {
		offset, err := f.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, err
		}
		r, err := nextRecord(f)
		if err != nil {
			if offset == 0 || (!errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF)) {
				return nil, err
			}
			if err = f.Truncate(offset); err != nil {
				return nil, err
			}
			break
		}
		j.apply(r)
		if r.Snapshot != nil {
			updates = append(updates, r.Snapshot)
		}
		if r.Update != nil {
			updates = append(updates, r.Update)
		}
		if r.Saving != nil || r.Disk != nil {
			intent = r
		}
	}
	if len(updates) == 0 {
		return nil, errors.New("missing design checkpoint")
	}
	if bytes.Equal(intent.Saving, disk) {
		if err = j.append(record{Disk: disk, Saved: intent.Saved}); err != nil {
			return nil, err
		}
	}
	if !bytes.Equal(j.disk, disk) {
		return nil, j.setAside()
	}
	return updates, nil
}

func (j *journal) setAside() error {
	current := filepath.Join(j.dir, "current")
	var err error
	if j.revision > j.saved {
		err = os.Rename(current, filepath.Join(j.dir, "unsaved-"+j.generation))
	} else {
		err = os.Remove(current)
	}
	if err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(j.dir, "dirty"))
	*j = journal{dir: j.dir}
	return state.SyncDir(j.dir)
}
