package devenv

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/toolsets"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

type requirements struct {
	node, manager, goTool requirement
	managerName           string
	additional            map[string]*requirement
}

var manifestNames = append(toolsets.Manifests(), ".tool-versions", "mise.toml")

// Only read known, top-level data files. Never source a version manager or
// ask a tool in the checkout to interpret its configuration.
func readRequirements(checkout string) (requirements, error) {
	root, err := os.OpenRoot(checkout)
	if err != nil {
		return requirements{}, errors.New("cannot open checkout to read tool requirements")
	}
	defer root.Close()
	var r requirements
	for _, name := range manifestNames {
		data, err := ReadManifest(root, name)
		if err != nil {
			return requirements{}, err
		}
		if data == nil {
			continue
		}
		switch name {
		case ".nvmrc", ".node-version":
			err = r.nodeFile(name, string(data))
		case "package.json":
			err = r.packageJSON(data)
		case "go.mod", "go.work":
			err = r.goFile(name, string(data))
		default:
			err = r.toolsetFile(name, data)
		}
		if err != nil {
			return requirements{}, err
		}
	}
	return r, nil
}

const maxManifestBytes = 1 << 20

// ReadManifest reads one regular file of at most 1 MiB inside the checkout. A missing file returns nil.
func ReadManifest(root *os.Root, name string) ([]byte, error) {
	return ReadManifestLimit(root, name, maxManifestBytes)
}

// ReadManifestLimit applies the file's own byte limit to both inspection and reading.
func ReadManifestLimit(root *os.Root, name string, limit int) ([]byte, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(limit) {
		if limit == maxManifestBytes {
			return nil, fmt.Errorf("%s must be a regular file of at most 1 MiB", name)
		}
		return nil, fmt.Errorf("%s must be a regular file of at most %d bytes", name, limit)
	}
	// A checkout can change between inspection and open. Avoid waiting on
	// a substituted pipe, and check the opened identity before reading.
	f, err := root.OpenFile(name, os.O_RDONLY|platform.Nonblock, 0)
	if err != nil {
		return nil, fmt.Errorf("cannot open %s", name)
	}
	defer f.Close()
	got, err := f.Stat()
	if err != nil || !got.Mode().IsRegular() || !os.SameFile(info, got) {
		return nil, fmt.Errorf("%s changed while reading tool requirements", name)
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || len(data) > limit {
		return nil, fmt.Errorf("cannot read %s within the %d byte limit", name, limit)
	}
	return data, nil
}

func (r *requirements) nodeFile(name, data string) error {
	var value string
	for line := range strings.SplitSeq(data, "\n") {
		line, _, _ = strings.Cut(line, "#")
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		if value != "" {
			return fmt.Errorf("%s must declare one Node.js version", name)
		}
		value = strings.TrimPrefix(line, "v")
		if _, n, ok := parseRelease(value); !ok || n == 0 {
			return fmt.Errorf("%s needs a numeric Node.js version", name)
		}
	}
	if value == "" {
		return fmt.Errorf("%s is missing a Node.js version", name)
	}
	return r.node.add(name, value)
}

func (r *requirements) packageJSON(data []byte) error {
	var pkg map[string]json.RawMessage
	if json.Unmarshal(data, &pkg) != nil || pkg == nil {
		return errors.New("package.json must contain a JSON object")
	}
	if raw, found := pkg["engines"]; found {
		var engines map[string]json.RawMessage
		if json.Unmarshal(raw, &engines) != nil || engines == nil {
			return errors.New("package.json engines must contain a JSON object")
		}
		if raw, found := engines["node"]; found {
			var expr string
			if json.Unmarshal(raw, &expr) != nil {
				return errors.New("package.json engines.node must be a version range string")
			}
			if err := r.node.add("package.json engines.node", expr); err != nil {
				return err
			}
		}
	}
	raw, found := pkg["packageManager"]
	if !found {
		return nil
	}
	var pin string
	if json.Unmarshal(raw, &pin) != nil {
		return errors.New("package.json packageManager must be a string")
	}
	name, spec, _ := strings.Cut(pin, "@")
	if name != "npm" && name != "pnpm" && name != "yarn" && name != "bun" {
		return errors.New("package.json packageManager must pin npm, pnpm, Yarn or Bun")
	}
	version, hash, hashed := strings.Cut(spec, "+")
	if !validVersion(version) || (hashed && !corepackHash(hash)) {
		return errors.New("package.json packageManager needs an exact version with an optional Corepack hash")
	}
	r.managerName = name
	if nodeManager(name) && !r.node.required() {
		if err := r.node.add("package.json packageManager", "*"); err != nil {
			return err
		}
	}
	return r.manager.add("package.json packageManager "+name, version)
}

// The hash describes the distribution archive. It is not part of the
// installed program's version and cannot be verified by a version probe.
func corepackHash(hash string) bool {
	algorithm, digest, _ := strings.Cut(hash, ".")
	size := map[string]int{"sha1": 40, "sha224": 56, "sha256": 64, "sha384": 96, "sha512": 128}[algorithm]
	if size == 0 || len(digest) != size {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}

func (r *requirements) goFile(name, data string) error {
	var block bool
	seen := make(map[string]bool)
	for line := range strings.SplitSeq(data, "\n") {
		line, _, _ = strings.Cut(line, "//")
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if block {
			block = fields[0] != ")"
			continue
		}
		directive := fields[0]
		if directive != "go" && directive != "toolchain" {
			block = fields[len(fields)-1] == "("
			continue
		}
		source := name + " " + directive
		if len(fields) != 2 || seen[directive] {
			return fmt.Errorf("%s directive is invalid or repeated", source)
		}
		seen[directive] = true
		value := fields[1]
		if directive == "toolchain" {
			if value == "default" {
				continue
			}
			var ok bool
			if value, ok = strings.CutPrefix(value, "go"); !ok {
				return fmt.Errorf("%s needs a Go toolchain name", source)
			}
		}
		_, n, ok := parseRelease(value)
		if !ok || n < 2 || strings.ContainsAny(value, "xX*") {
			return fmt.Errorf("%s needs a numeric Go version", source)
		}
		if directive == "go" {
			value = ">=" + value
		} else if n == 2 {
			value += ".0"
		}
		if err := r.goTool.add(source, value); err != nil {
			return err
		}
	}
	if !r.goTool.required() {
		return r.goTool.add(name, "*")
	}
	return nil
}

func nodeManager(name string) bool {
	return name == "npm" || name == "pnpm" || name == "yarn"
}

func (r *requirements) named(name string) *requirement {
	switch name {
	case "node":
		return &r.node
	case "go":
		return &r.goTool
	case r.managerName:
		return &r.manager
	}
	if r.additional == nil {
		r.additional = map[string]*requirement{}
	}
	if r.additional[name] == nil {
		r.additional[name] = &requirement{}
	}
	return r.additional[name]
}

func (r *requirements) all() []string {
	var names []string
	for _, name := range toolsets.Names() {
		if r.named(name).required() {
			names = append(names, name)
		}
	}
	return names
}

func (r *requirements) finish(minimum map[string]string) error {
	for _, name := range append(toolsets.Names(), "python3") {
		if version, needed := minimum[name]; needed {
			target := r.named(toolName(name))
			expr := "*"
			if version != "" {
				expr = ">=" + version
			}
			if name == "python3" {
				target.program = name
			}
			if err := target.add("test suite "+name, expr); err != nil {
				return err
			}
		}
	}
	for _, name := range []string{"npm", "pnpm", "yarn"} {
		if r.named(name).required() && !r.node.required() {
			return r.node.add("required by "+name, "*")
		}
	}
	return nil
}
