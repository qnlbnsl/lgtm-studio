package folders

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"golang.org/x/sys/unix"
)

// TestMakeRepositoryDefaultFlush covers issue 1739. The other flush tests replace the directory
// flush, so a default that returned success without flushing passed them. Here the option is
// unset. After publication the kernel refuses the flush of one directory, chosen by its
// descriptor, and creation must report that its outcome is unknown. Refusing the flush of an
// unrelated descriptor changes nothing, so the two refusals show that the default flushes both
// the published directory and its root.
func TestMakeRepositoryDefaultFlush(t *testing.T) {
	// Serial. This case changes the process environment.
	arch := map[string]uint32{"amd64": unix.AUDIT_ARCH_X86_64, "arm64": unix.AUDIT_ARCH_AARCH64}[runtime.GOARCH]
	if arch == 0 {
		t.Skip("the flush filter of this test knows the system call numbers of amd64 and arm64 only")
	}
	for _, refused := range []string{"none", "published directory", "root"} {
		t.Run("refused flush of "+refused, func(t *testing.T) {
			// Serial. This case changes the process environment.
			f, root, opts := newMakeRepositoryFixture(t)
			const name = "repo"
			unrelated, err := os.Open(os.DevNull)
			if err != nil {
				t.Fatal("open the unrelated descriptor of the control case")
			}
			defer unrelated.Close()
			rootFD, stageFD := -1, -1
			opts.BeforeStageOpen = func(parent int, _ string) error {
				rootFD = parent
				return nil
			}
			initGit := opts.InitGit
			opts.InitGit = func(ctx context.Context, dir *os.File) error {
				stageFD = int(dir.Fd())
				return initGit(ctx, dir)
			}
			// The error stays set when creation never reaches publication.
			var filterErr error = errRepositoryFixture
			opts.AfterPublish = func(context.Context) error {
				fd := int(unrelated.Fd())
				switch refused {
				case "published directory":
					fd = stageFD
				case "root":
					fd = rootFD
				}
				if fd < 0 || stageFD == rootFD {
					return errRepositoryFixture
				}
				filterErr = refuseFlushOnThisThread(arch, fd)
				return filterErr
			}

			type outcome struct {
				facts   *linkv1.FolderFacts
				refusal linkv1.RepositoryRefusal
				err     error
			}
			done := make(chan outcome, 1)
			go func() {
				// The filter binds this thread alone. The goroutine ends locked, so the runtime ends
				// the thread with it, and no other goroutine ever runs under the filter.
				runtime.LockOSThread()
				facts, refusal, err := makeRepositoryForTest(t, root, root, name, opts)
				done <- outcome{facts, refusal, err}
			}()
			got := <-done
			if filterErr != nil {
				t.Fatalf("creation did not reach publication, or the flush filter was not installed: %v", filterErr)
			}
			if refused == "none" {
				if got.facts == nil || got.refusal != repositoryOK || got.err != nil {
					t.Fatalf("creation failed although no flush of its directories was refused (refusal %s, error %T)", got.refusal, got.err)
				}
			} else {
				requireUnknownRepositoryOutcome(t, got.facts, got.refusal, got.err)
			}
			requireRepositoryEntries(t, root, name)
			requireInspectableRepository(t, f, filepath.Join(root, name))
		})
	}
}

// refuseFlushOnThisThread installs a seccomp filter on the calling thread that fails each flush of
// the descriptor fd with an input and output error and allows every other system call.
func refuseFlushOnThisThread(arch uint32, fd int) error {
	const (
		load   = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
		equals = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
		answer = unix.BPF_RET | unix.BPF_K
	)
	// The offsets are those of struct seccomp_data: the call number, the architecture and, on a
	// little-endian machine, the low half of the first argument.
	program := []unix.SockFilter{
		{Code: load, K: 4},
		{Code: equals, Jt: 0, Jf: 5, K: arch},
		{Code: load, K: 0},
		{Code: equals, Jt: 0, Jf: 3, K: uint32(unix.SYS_FSYNC)},
		{Code: load, K: 16},
		{Code: equals, Jt: 0, Jf: 1, K: uint32(fd)},
		{Code: answer, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EIO)},
		{Code: answer, K: unix.SECCOMP_RET_ALLOW},
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	filter := unix.SockFprog{Len: uint16(len(program)), Filter: &program[0]}
	return unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&filter)), 0, 0)
}
