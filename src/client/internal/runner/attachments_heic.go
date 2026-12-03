package runner

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const heicConversionLimit = 30 * time.Second
const attachmentJPEG = "image/jpeg"

func heicJPEGPath(source string) string {
	return strings.TrimSuffix(source, ".bin") + ".jpg"
}

// convertAttachmentHEIC publishes a JPEG beside a verified original. The original remains
// available when the converter is absent, fails, or produces an invalid output.
func convertAttachmentHEIC(ctx context.Context, source string) {
	target := heicJPEGPath(source)
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, heicConversionLimit)
	defer cancel()
	var tool string
	switch runtime.GOOS {
	case "darwin":
		tool = "sips"
	case "linux":
		tool = "heif-convert"
	default:
		return
	}
	program, err := exec.LookPath(tool)
	if err != nil {
		return
	}
	program, err = filepath.EvalSymlinks(program)
	if err != nil {
		return
	}
	digest, ok := heicConverterDigest(program)
	if !ok {
		return
	}

	work, err := os.MkdirTemp(filepath.Dir(source), ".heic-*")
	if err != nil {
		return
	}
	remove := true
	defer func() {
		if remove {
			_ = os.RemoveAll(work)
		}
	}()
	dir, err := os.Open(work)
	if err != nil {
		return
	}
	defer dir.Close()
	output := filepath.Join(work, "image.jpg")
	args := []string{source, output}
	if tool == "sips" {
		args = []string{"-s", "format", "jpeg", source, "--out", output}
	}
	journal := filepath.Join(work, "guard.json")
	process, err := startGuard(ctx, guardSpec{
		Launch:           adapterLaunch{Program: program, Args: args, Members: map[string][32]byte{program: digest}},
		Directory:        dir,
		Env:              []string{"TMPDIR=" + work},
		JournalPath:      journal,
		CommandFileLimit: attachmentFileLimit,
	})
	if err != nil {
		// A failed start can still leave a guard journal. Keep it until cleanup is proved.
		if _, statErr := os.Lstat(journal); !errors.Is(statErr, os.ErrNotExist) {
			cleanup, finish := context.WithTimeout(context.WithoutCancel(ctx), acpCleanupLimit)
			defer finish()
			remove = recoverGuard(cleanup, journal, nil) == nil
		}
		return
	}
	_ = process.Input.Close()
	defer process.Output.Close()
	defer process.Stop()
	go func() { _, _ = io.Copy(io.Discard, process.Output) }()
	if process.GroupGone(ctx) != nil {
		_ = process.Stop()
		cleanup, finish := context.WithTimeout(context.WithoutCancel(ctx), acpCleanupLimit)
		defer finish()
		remove = process.GroupGone(cleanup) == nil
		return
	}
	if ctx.Err() != nil || !process.commandSucceeded {
		return
	}

	file, _, err := openAttachmentJPEG(output)
	if err != nil {
		return
	}
	if errors.Join(file.Chmod(0o600), file.Close()) == nil {
		_ = os.Rename(output, target)
	}
}

func heicConverterDigest(path string) ([32]byte, bool) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return [32]byte{}, false
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return [32]byte{}, false
	}
	digest := sha256.New()
	_, err = io.Copy(digest, file)
	return [32]byte(digest.Sum(nil)), err == nil
}

// openAttachmentJPEG checks the converter output with the same type sniff as the original.
func openAttachmentJPEG(path string) (*os.File, int64, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, 0, err
	}
	file := os.NewFile(uintptr(fd), path)
	info, err := file.Stat()
	if err == nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= attachmentFileLimit {
		var head [attachmentSniffBytes]byte
		n, err := file.ReadAt(head[:], 0)
		if (err == nil || errors.Is(err, io.EOF)) && sniffAttachmentType(head[:n]) == attachmentJPEG {
			return file, info.Size(), nil
		}
	}
	_ = file.Close()
	return nil, 0, errAttachmentMismatch
}

func readConvertedHEIC(path string) (uint64, []byte, bool) {
	file, size, err := openAttachmentJPEG(path)
	if err != nil {
		return 0, nil, false
	}
	defer file.Close()
	if size > attachmentImageBlockLimit {
		return uint64(size), nil, true
	}
	data, err := io.ReadAll(io.LimitReader(file, size+1))
	if err != nil || int64(len(data)) != size || sniffAttachmentType(data) != attachmentJPEG {
		return 0, nil, false
	}
	return uint64(size), data, true
}
