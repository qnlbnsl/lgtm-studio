package terminal

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
)

const MaxImageBytes = 8 << 20

var errImage = errors.New("invalid terminal image")

// SaveImage places a paste beside the shell's socket, outside the checkout.
// A reconnect reuses that private directory. The keeper removes it on exit.
func (m *Manager) SaveImage(id string, data []byte) (string, error) {
	if len(data) == 0 || len(data) > MaxImageBytes {
		return "", errImage
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (kind != "jpeg" && kind != "png") || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 32000000/cfg.Height {
		return "", errImage
	}
	rec, err := m.find(id)
	if err != nil || rec.Agent != "" || !validSocket(rec.Socket) {
		return "", ErrNotFound
	}
	dir := filepath.Dir(rec.Socket)
	m.mu.Lock()
	defer m.mu.Unlock()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var size int64
	count := 0
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "clipboard-") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return "", err
		}
		size += info.Size()
		count++
	}
	if count >= 64 || size+int64(len(data)) > 64<<20 {
		return "", ErrLimit
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return "", err
	}
	name := filepath.Join(dir, "clipboard-"+hex.EncodeToString(nonce[:])+"."+kind)
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}
