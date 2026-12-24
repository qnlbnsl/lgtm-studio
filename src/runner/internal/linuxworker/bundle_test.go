package linuxworker

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"strings"
	"testing"
)

const fixtureRunnerName = "usr/local/bin/lgtm-runner"

func bundleFixture(t *testing.T, entries ...tar.Header) []byte {
	t.Helper()
	var image bytes.Buffer
	w := tar.NewWriter(&image)
	for _, entry := range entries {
		const config = "[automount]\nenabled=false\nmountFsTab=false\n[interop]\nenabled=false\nappendWindowsPath=false\n[user]\ndefault=lgtm\n"
		if entry.Name == "etc/wsl.conf" {
			entry.Size = int64(len(config))
		}
		if err := w.WriteHeader(&entry); err != nil {
			t.Fatal(err)
		}
		if entry.Size == 0 {
			continue
		}
		if entry.Size > runnerLimit {
			// Supply only an oversized header. The reader must reject it
			// before trying to allocate or read the claimed contents.
			return image.Bytes()
		}
		content := bytes.Repeat([]byte{'x'}, int(entry.Size))
		if entry.Name == "etc/wsl.conf" {
			content = []byte(config)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return image.Bytes()
}

func bundleDigest(image []byte) io.Reader {
	return strings.NewReader(fmt.Sprintf("%x  rootfs.tar\n", sha256.Sum256(image)))
}

func TestBundledRunnerChecksEntireImage(t *testing.T) {
	t.Parallel()
	original := bundleFixture(t,
		tar.Header{Name: "usr/local/bin/", Typeflag: tar.TypeDir, Mode: 0o755},
		tar.Header{Name: fixtureRunnerName, Typeflag: tar.TypeReg, Mode: 0o755, Size: 17},
		tar.Header{Name: "etc/wsl.conf", Typeflag: tar.TypeReg, Mode: 0o644},
		tar.Header{Name: "usr/bin/git", Typeflag: tar.TypeReg, Mode: 0o755, Size: 81 << 10},
		tar.Header{Name: "bin", Typeflag: tar.TypeSymlink, Linkname: "usr/bin"},
	)
	padded := append(bytes.Clone(original), make([]byte, 64<<10)...)
	stream := bytes.NewBuffer(padded)
	got, err := bundledRunner(stream, bundleDigest(padded))
	if err != nil || string(got) != strings.Repeat("x", 17) || stream.Len() != 0 {
		t.Fatalf("runner extraction failed, %d bytes left, error %v", stream.Len(), err)
	}
	other := fmt.Sprintf("%x  other.tar\n", sha256.Sum256(padded))
	for _, sum := range []io.Reader{bundleDigest(original), strings.NewReader("broken"), strings.NewReader(other)} {
		if got, err := bundledRunner(bytes.NewReader(padded), sum); err == nil || got != nil {
			t.Fatal("returned a runner without verifying the image trailer")
		}
	}
}

func TestBundledRunnerRefusesUntrustedEntries(t *testing.T) {
	t.Parallel()
	good := tar.Header{Name: fixtureRunnerName, Typeflag: tar.TypeReg, Mode: 0o755, Size: 17}
	image := bundleFixture(t, good)
	cases := map[string][]byte{
		"missing":           bundleFixture(t),
		"duplicate":         bundleFixture(t, good, good),
		"concatenated":      append(bytes.Clone(image), image...),
		"truncated body":    image[:515],
		"truncated trailer": image[:len(image)-512],
		"malformed":         []byte("invalid tar"),
		"link ancestor":     bundleFixture(t, tar.Header{Name: "usr/local", Typeflag: tar.TypeSymlink, Linkname: "elsewhere"}, good),
		"runner link":       bundleFixture(t, tar.Header{Name: fixtureRunnerName, Typeflag: tar.TypeSymlink, Linkname: "elsewhere"}),
		"hard link":         bundleFixture(t, tar.Header{Name: fixtureRunnerName, Typeflag: tar.TypeLink, Linkname: "elsewhere"}),
		"directory":         bundleFixture(t, tar.Header{Name: fixtureRunnerName + "/", Typeflag: tar.TypeDir, Mode: 0o755}),
		"fifo":              bundleFixture(t, tar.Header{Name: fixtureRunnerName, Typeflag: tar.TypeFifo, Mode: 0o755}),
	}
	for _, name := range []string{"/" + fixtureRunnerName, "./" + fixtureRunnerName, "usr/../" + fixtureRunnerName, "usr//local/bin/lgtm-runner", `usr\local\bin\lgtm-runner`} {
		alias := good
		alias.Name = name
		cases[name] = bundleFixture(t, good, alias)
	}
	for name, change := range map[string]func(*tar.Header){
		"wrong owner":    func(h *tar.Header) { h.Uid = 1 },
		"wrong group":    func(h *tar.Header) { h.Gid = 1 },
		"writable":       func(h *tar.Header) { h.Mode = 0o775 },
		"not executable": func(h *tar.Header) { h.Mode = 0o644 },
		"setuid":         func(h *tar.Header) { h.Mode = 0o4755 },
		"empty":          func(h *tar.Header) { h.Size = 0 },
		"oversized":      func(h *tar.Header) { h.Size = runnerLimit + 1 },
	} {
		entry := good
		change(&entry)
		cases[name] = bundleFixture(t, entry)
	}
	for name, image := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got, err := bundledRunner(bytes.NewReader(image), bundleDigest(image)); got != nil || err == nil {
				t.Fatal("accepted a malformed worker image with a matching checksum")
			}
		})
	}
}
