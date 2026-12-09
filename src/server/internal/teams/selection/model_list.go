package selection

import (
	_ "embed"

	"github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

//go:embed registry.json
var modelList []byte

// ShippedModelList loads a detached versioned policy list. Existing launch paths continue to
// use the legacy registry until the later storage and enforcement stages wire the new resolver.
func ShippedModelList() (*modeldefaults.List, error) { return modeldefaults.Load(modelList) }
