package importpaths

import (
	"slices"
	"strings"
)

const (
	DefaultDrawing = "design/import-interface.fig"
	Setup          = ".lgtm/studio.json"
)

// An import may change any file in these folders, but only the named files in .lgtm.
var deliveryFolders = []string{"design/", "src/frontend/mockups/", "docs/"}
var deliveryFiles = []string{Setup, ".lgtm/repository.md", ".lgtm/tests.json"}

// Deliverable checks a repository-relative Git path without rewriting its bytes.
func Deliverable(name string) bool {
	for _, folder := range deliveryFolders {
		if strings.HasPrefix(name, folder) {
			return true
		}
	}
	return slices.Contains(deliveryFiles, name)
}

// DeliveryPaths names exactly the paths checked by Deliverable.
func DeliveryPaths() string {
	return strings.Join(deliveryFolders, ", ") + " and the individual files " + strings.Join(deliveryFiles, ", ")
}

// DesignGuide identifies the design folder's introduction and navigation
// reference. They describe how to review the product, independently of its
// drawing, design contract and tokens.
func DesignGuide(name string) bool {
	return name == "design/README.md" || name == "design/flows.md"
}
