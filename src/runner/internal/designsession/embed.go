//go:build openpencil && !windows

package designsession

import _ "embed"

//go:embed worker.tar.gz
var archive []byte
