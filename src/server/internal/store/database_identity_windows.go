package store

import (
	"os"
	"strconv"
	"syscall"
)

func localFileID(info os.FileInfo) string {
	return strconv.FormatInt(info.Sys().(*syscall.Win32FileAttributeData).CreationTime.Nanoseconds(), 10)
}
