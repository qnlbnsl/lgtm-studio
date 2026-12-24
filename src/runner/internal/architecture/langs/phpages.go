package langs

import (
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
)

// A site of plain PHP has no routes: a web server answers each script under its document root at
// the script's own address, so public/orders/save.php answers /orders/save.php and an index.php
// answers its folder's address. A file or a folder whose name starts with an underscore or a dot
// is not served. The join step drops a page that another file includes, and every page of a
// document root whose index.php loads Composer's autoloader, since a framework then answers there.

// phPage adds the page of a PHP script under a document root that declares no routes of its own.
func (s *lightScan) phPage() {
	if s.phRouted || len(s.f.Endpoints) > 0 || s.f.onceSeen("hint", "test") {
		return
	}
	_, address, ok := architecture.PHPDocumentRoot(s.file)
	if !ok {
		return
	}
	for _, imp := range s.f.Imports {
		if strings.HasSuffix(imp.Spec, "vendor/autoload.php") {
			// A front controller of a framework, whose routes are read elsewhere.
			return
		}
	}
	line := 1
	if at := strings.Index(string(s.m.src), "<?php"); at >= 0 {
		line = s.m.lines.line(at)
	}
	s.f.endpoint(architecture.Endpoint{Kind: architecture.KindHTTP, Address: address, Line: line, Mount: architecture.DocumentPage})
}
