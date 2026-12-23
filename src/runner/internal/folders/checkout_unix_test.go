//go:build unix

package folders

import (
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func outsideAccessTime(t *testing.T, path string) time.Time {
	t.Helper()
	var stat unix.Stat_t
	if err := unix.Stat(path, &stat); err != nil {
		t.Fatal("could not read the access time of an outside file")
	}
	return time.Unix(stat.Atim.Unix())
}
