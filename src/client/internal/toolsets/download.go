package toolsets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const metadataLimit = 32 << 20

var (
	errSourceNotFound  = errors.New("tool source returned HTTP 404")
	errArchiveChecksum = errors.New("the tool source did not publish a checksum for the archive")
)

type fetcher struct {
	ctx      context.Context
	client   *http.Client
	redirect func(string) string
}

func (f *fetcher) get(address, accept string) (*http.Response, error) {
	if f.redirect != nil {
		address = f.redirect(address)
	}
	req, err := http.NewRequestWithContext(f.ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errors.New("invalid tool source address")
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		if f.ctx.Err() != nil {
			return nil, f.ctx.Err()
		}
		return nil, fmt.Errorf("cannot reach tool source %s", req.URL.Hostname())
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("%s: %w", req.URL.Hostname(), errSourceNotFound)
		}
		return nil, fmt.Errorf("tool source %s returned HTTP %d", req.URL.Hostname(), resp.StatusCode)
	}
	return resp, nil
}

func (f *fetcher) metadata(address, accept string) ([]byte, error) {
	data, _, err := f.metadataResponse(address, accept)
	return data, err
}

func (f *fetcher) metadataResponse(address, accept string) ([]byte, http.Header, error) {
	resp, err := f.get(address, accept)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, metadataLimit+1))
	if err != nil || len(data) > metadataLimit {
		return nil, nil, errors.New("cannot read tool source metadata within the size limit")
	}
	return data, resp.Header, nil
}

func (f *fetcher) json(address, accept string, value any) error {
	_, err := f.jsonResponse(address, accept, value)
	return err
}

func (f *fetcher) jsonResponse(address, accept string, value any) (http.Header, error) {
	data, headers, err := f.metadataResponse(address, accept)
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(data, value) != nil {
		return nil, errors.New("tool source returned invalid release metadata")
	}
	return headers, nil
}

func (f *fetcher) checksums(address, filename string) (string, error) {
	data, err := f.metadata(address, "")
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && path.Base(strings.TrimPrefix(fields[1], "*")) == filename ||
			len(fields) == 1 {
			return "sha256:" + fields[0], nil
		}
	}
	return "", errArchiveChecksum
}

func digest(checksum string) (hash.Hash, []byte, error) {
	kind, encoded, _ := strings.Cut(checksum, ":")
	var h hash.Hash
	var decode func(string) ([]byte, error)
	switch kind {
	case "sha512", "sha384", "sha256":
		h = map[string]func() hash.Hash{"sha512": sha512.New, "sha384": sha512.New384, "sha256": sha256.New}[kind]()
		decode = hex.DecodeString
	case "sri":
		// npm may publish more than one digest. Use the strongest supported one.
		for _, algorithm := range []string{"sha512", "sha384", "sha256"} {
			for field := range strings.FieldsSeq(encoded) {
				if b64, ok := strings.CutPrefix(field, algorithm+"-"); ok {
					b, err := base64.StdEncoding.DecodeString(b64)
					if err == nil {
						return digest(algorithm + ":" + hex.EncodeToString(b))
					}
				}
			}
		}
	}
	if h != nil {
		if expected, err := decode(encoded); err == nil && len(expected) == h.Size() {
			return h, expected, nil
		}
	}
	return nil, nil, errors.New("the tool source did not provide a supported checksum")
}

type installation struct {
	*fetcher
	stage, work              string
	downloadLeft, unpackLeft int64
	entryLimit, entries      int
}

func (i *installation) download(a artifact, dest string) error {
	h, want, err := digest(a.checksum)
	if err != nil {
		return err
	}
	resp, err := i.get(a.url, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.ContentLength > i.downloadLeft {
		return errors.New("tool download exceeds the size limit")
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return errors.New("cannot prepare the tool download")
	}
	file, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return errors.New("cannot save the tool download")
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(dest)
		}
	}()
	n, err := io.Copy(io.MultiWriter(file, h), io.LimitReader(resp.Body, i.downloadLeft+1))
	closeErr := file.Close()
	if n > i.downloadLeft {
		return errors.New("tool download exceeds the size limit")
	}
	if err != nil || closeErr != nil {
		return errors.New("cannot save the complete tool download")
	}
	if !bytes.Equal(h.Sum(nil), want) {
		return errors.New("tool download checksum mismatch")
	}
	i.downloadLeft -= n
	keep = true
	return nil
}

func assetName(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Path == "" {
		return ""
	}
	return path.Base(u.Path)
}
