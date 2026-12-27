package devenv

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/toolpath"
)

const resolutionCacheLimit = 128

type resolutionKey struct {
	checkout, home, path, state string
}

type manifestStamp struct {
	name string
	size int64
	mod  time.Time
}

type installationStamp struct {
	path string
	info os.FileInfo
}

type checkoutStamp struct {
	folder    os.FileInfo
	manifests []manifestStamp
}

func (s checkoutStamp) same(other checkoutStamp) bool {
	return os.SameFile(s.folder, other.folder) && slices.Equal(s.manifests, other.manifests)
}

type rememberedResolution struct {
	checkout  checkoutStamp
	files     []installationStamp
	programs  []string
	selection Selection
}

var resolutions = struct {
	sync.Mutex
	entries map[resolutionKey]rememberedResolution
}{entries: make(map[resolutionKey]rememberedResolution)}

func readCheckoutStamp(checkout string) (checkoutStamp, bool) {
	root, err := os.OpenRoot(checkout)
	if err != nil {
		return checkoutStamp{}, false
	}
	defer root.Close()
	folder, err := root.Stat(".")
	if err != nil {
		return checkoutStamp{}, false
	}
	stamp := checkoutStamp{folder: folder}
	for _, name := range manifestNames {
		info, err := root.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxManifestBytes {
			return checkoutStamp{}, false
		}
		stamp.manifests = append(stamp.manifests, manifestStamp{name, info.Size(), info.ModTime()})
	}
	return stamp, true
}

func (k resolutionKey) recall(checkout checkoutStamp) (Selection, bool) {
	resolutions.Lock()
	entry, ok := resolutions.entries[k]
	resolutions.Unlock()
	if !ok || !entry.checkout.same(checkout) {
		return Selection{}, false
	}
	for _, stamp := range entry.files {
		info, err := os.Stat(stamp.path)
		if err != nil || !sameInstallation(stamp.info, info) {
			return Selection{}, false
		}
	}
	if len(entry.programs) > 0 {
		trusted := toolpath.ToolCheck(k.home)
		for _, program := range entry.programs {
			if !trusted(program) {
				return Selection{}, false
			}
		}
	}
	return cloneSelection(entry.selection), true
}

func (k resolutionKey) remember(checkout checkoutStamp, selection Selection, selected []tool) {
	current, ok := readCheckoutStamp(k.checkout)
	if !ok || !current.same(checkout) {
		return
	}
	entry := rememberedResolution{checkout: checkout, selection: cloneSelection(selection)}
	var directories []string
	for _, item := range selected {
		program := filepath.Join(item.bin, item.binary)
		info, err := os.Stat(program)
		if err != nil || item.probed == nil || !sameInstallation(item.probed, info) {
			return
		}
		entry.files = append(entry.files, installationStamp{program, info})
		if !item.managed {
			entry.programs = append(entry.programs, program)
		}
		for _, dir := range append([]string{item.bin}, item.roots...) {
			if !slices.Contains(directories, dir) {
				directories = append(directories, dir)
			}
		}
	}
	for _, dir := range directories {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return
		}
		entry.files = append(entry.files, installationStamp{dir, info})
	}
	resolutions.Lock()
	defer resolutions.Unlock()
	if _, exists := resolutions.entries[k]; !exists && len(resolutions.entries) >= resolutionCacheLimit {
		for old := range resolutions.entries {
			delete(resolutions.entries, old)
			break
		}
	}
	resolutions.entries[k] = entry
}

func sameInstallation(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func cloneSelection(s Selection) Selection {
	return Selection{Bins: slices.Clone(s.Bins), ReadOnly: slices.Clone(s.ReadOnly), Versions: maps.Clone(s.Versions)}
}
