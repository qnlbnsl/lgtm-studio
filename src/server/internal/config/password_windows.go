package config

import (
	"os"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

func protectedPassword(f *os.File, info os.FileInfo) bool { return platform.Private(f, info) }
