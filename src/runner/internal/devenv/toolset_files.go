package devenv

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/toolsets"
)

func (r *requirements) toolsetFile(name string, data []byte) error {
	switch name {
	case ".python-version":
		return r.pin(name, "python", plainPin(string(data)))
	case ".java-version":
		return r.pin(name, "java", plainPin(string(data)))
	case ".dvmrc":
		return r.pin(name, "deno", plainPin(string(data)))
	case "rust-toolchain":
		if !strings.HasPrefix(plainPin(string(data)), "[") {
			return r.pin(name, "rust", plainPin(string(data)))
		}
		fallthrough
	case "rust-toolchain.toml":
		var spec struct{ Toolchain struct{ Channel string } }
		if toml.Unmarshal(data, &spec) != nil {
			return fmt.Errorf("%s must contain a valid toolchain table", name)
		}
		return r.pin(name, "rust", spec.Toolchain.Channel)
	case "pyproject.toml":
		var spec struct {
			Project struct {
				Python string `toml:"requires-python"`
			}
		}
		if toml.Unmarshal(data, &spec) != nil {
			return fmt.Errorf("%s must contain valid project metadata", name)
		}
		if len(spec.Project.Python) > 256 {
			return fmt.Errorf("%s requires-python version constraint is too long", name)
		}
		if spec.Project.Python != "" {
			const source = "pyproject.toml requires-python"
			python := r.named("python")
			for constraint := range strings.SplitSeq(spec.Project.Python, ",") {
				parts := pythonSpecifier(constraint)
				if len(parts) == 0 {
					return fmt.Errorf("%s needs a supported Python version specifier", source)
				}
				if err := python.addIntervals(source, constraint, parts); err != nil {
					return err
				}
			}
		}
	case ".sdkmanrc":
		for line := range strings.SplitSeq(string(data), "\n") {
			key, value, _ := strings.Cut(line, "=")
			if strings.TrimSpace(key) == "java" {
				return r.pin(name, "java", plainPin(value))
			}
		}
	case "deno.json":
		// The top-level version is the package version for publication.
		var spec struct{ Engines map[string]string }
		if json.Unmarshal(data, &spec) == nil && spec.Engines["deno"] != "" {
			return r.pin(name+" engines.deno", "deno", spec.Engines["deno"])
		}
	case ".tool-versions":
		seen := map[string]bool{}
		for line := range strings.SplitSeq(string(data), "\n") {
			line, _, _ = strings.Cut(line, "#")
			fields := strings.Fields(line)
			if len(fields) == 0 || toolsets.Binary(toolName(fields[0])) == "" {
				continue
			}
			tool := toolName(fields[0])
			if seen[tool] {
				return fmt.Errorf("%s repeats the %s requirement", name, tool)
			}
			seen[tool] = true
			if err := r.versionList(name, tool, fields[1:]); err != nil {
				return err
			}
		}
	case "mise.toml":
		var spec struct{ Tools map[string]any }
		if toml.Unmarshal(data, &spec) != nil {
			return fmt.Errorf("%s must contain a valid tools table", name)
		}
		for _, key := range slices.Sorted(maps.Keys(spec.Tools)) {
			if toolsets.Binary(toolName(key)) == "" {
				continue
			}
			values := spec.Tools[key]
			list, ok := values.([]any)
			if !ok {
				list = []any{values}
			}
			var versions []string
			for _, value := range list {
				if table, ok := value.(map[string]any); ok {
					value = table["version"]
				}
				if v, ok := value.(string); ok {
					versions = append(versions, v)
				} else {
					return fmt.Errorf("%s tools.%s needs a version string", name, toolName(key))
				}
			}
			if err := r.versionList(name, key, versions); err != nil {
				return err
			}
		}
	}
	return nil
}

func plainPin(data string) string {
	var lines []string
	for line := range strings.SplitSeq(data, "\n") {
		line, _, _ = strings.Cut(line, "#")
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// Python compares stable releases after padding missing components with zeros.
// Only a trailing dot and asterisk makes equality a prefix comparison.
func pythonSpecifier(text string) []interval {
	text = strings.TrimSpace(text)
	value := strings.TrimLeft(text, "<>=!~")
	op := text[:len(text)-len(value)]
	value = strings.TrimSpace(value)
	value, prefix := strings.CutSuffix(value, ".*")
	if strings.ContainsAny(value, "xX*") || prefix && op != "==" && op != "!=" {
		return nil
	}
	v, precision, ok := parseRelease(value)
	if !ok || precision == 0 {
		return nil
	}
	next := v.next(3)
	if prefix {
		next = v.next(precision)
	}
	limit := release{}.next(0)
	switch op {
	case "==":
		return []interval{{v, next}}
	case "!=":
		return []interval{{high: v}, {next, limit}}
	case ">=":
		return []interval{{v, limit}}
	case ">":
		return []interval{{next, limit}}
	case "<=":
		return []interval{{high: next}}
	case "<":
		return []interval{{high: v}}
	case "~=":
		if precision >= 2 {
			return []interval{{v, v.next(precision - 1)}}
		}
	}
	return nil
}

func toolName(key string) string {
	switch key {
	case "nodejs":
		return "node"
	case "golang":
		return "go"
	case "python3":
		return "python"
	}
	return key
}

func (r *requirements) versionList(source, key string, versions []string) error {
	name := toolName(key)
	if toolsets.Binary(name) == "" {
		return nil
	}
	for i, v := range versions {
		versions[i] = normalizePin(name, v)
	}
	return r.pin(source+" "+name, name, strings.Join(versions, " || "))
}

func (r *requirements) pin(source, name, v string) error {
	if strings.ContainsAny(v, "\r\n") {
		return fmt.Errorf("%s must declare one version or range", source)
	}
	return r.named(name).add(source, normalizePin(name, v))
}

func normalizePin(name, v string) string {
	if (name == "rust" && v == "stable") || v == "system" {
		return "*"
	}
	if name == "java" {
		v = strings.TrimSuffix(v, "-tem")
	}
	if name == "go" {
		v = strings.TrimPrefix(v, "go")
	}
	return v
}
