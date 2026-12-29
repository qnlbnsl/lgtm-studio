package display

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strconv"
	"strings"
)

// compressFrom is the size below which a compressed answer saves no packet.
const compressFrom = 1400

// compress returns the body of an answer, with gzip when the client accepts it and the media type
// gains from it. The fast level keeps a script of some megabytes within a few tens of milliseconds.
func compress(r *http.Request, header http.Header, media string, data []byte) []byte {
	if len(data) < compressFrom || !compressible(media) {
		return data
	}
	header.Set("Vary", "Accept-Encoding")
	if !acceptsGzip(r) {
		return data
	}
	var out bytes.Buffer
	w, _ := gzip.NewWriterLevel(&out, gzip.BestSpeed)
	_, _ = w.Write(data)
	_ = w.Close()
	header.Set("Content-Encoding", "gzip")
	return out.Bytes()
}

func compressible(media string) bool {
	media, _, _ = strings.Cut(media, ";")
	switch media = strings.TrimSpace(media); media {
	case "application/javascript", "application/json", "application/wasm", "application/xml", "application/manifest+json", "image/svg+xml", "font/ttf", "font/otf":
		return true
	}
	return strings.HasPrefix(media, "text/")
}

func acceptsGzip(r *http.Request) bool {
	for _, line := range r.Header.Values("Accept-Encoding") {
		for item := range strings.SplitSeq(line, ",") {
			name, quality, weighted := strings.Cut(item, ";")
			if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
				continue
			}
			q, err := strconv.ParseFloat(strings.TrimPrefix(strings.TrimSpace(quality), "q="), 64)
			return !weighted || (err == nil && q > 0)
		}
	}
	return false
}
