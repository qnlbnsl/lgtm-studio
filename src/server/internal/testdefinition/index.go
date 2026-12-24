package testdefinition

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"io/fs"
	"strings"
	"unicode"
)

// Entry maps repository path patterns to exact item names as listed by the runner.
// Tests names any files that must be frozen when review accepts these items.
type Entry struct {
	Paths []string `json:"paths"`
	Items []string `json:"items"`
	Tests []string `json:"tests,omitempty"`
}

// JSON's last-key-wins rule would let a proposal show two conflicting policies.
// Parse has checked the syntax before this walk.
func checkObjectKeys(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok != json.Delim('{') && tok != json.Delim('[') {
		return nil
	}
	var seen map[string]bool
	if tok == json.Delim('{') {
		seen = make(map[string]bool)
	}
	for dec.More() {
		if seen != nil {
			key, err := dec.Token()
			if err != nil {
				return err
			}
			name := key.(string)
			if seen[name] {
				return fmt.Errorf("The key %q appears twice in the same object.", name)
			}
			seen[name] = true
		}
		if err := checkObjectKeys(dec); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}

func (d Definition) checkPolicy(keys map[string]json.RawMessage) error {
	for _, key := range []string{"full_run", "interval_hours", "waivers", "non_logic"} {
		if string(keys[key]) == "null" {
			return fmt.Errorf("The value of %s cannot be null.", key)
		}
	}
	switch d.FullRun {
	case "request", "before_merge":
		if _, present := keys["interval_hours"]; present {
			return errors.New("Only a scheduled full run takes interval_hours.")
		}
	case "scheduled":
		if d.IntervalHours < 1 || d.IntervalHours > 8760 {
			return errors.New("A scheduled full run needs interval_hours between 1 and 8760.")
		}
	default:
		return errors.New("The full_run policy must be request, scheduled or before_merge.")
	}
	if err := checkStrings("waivers", d.Waivers, exactFile); err != nil {
		return err
	}
	return checkPatterns("non_logic", d.NonLogic)
}

func (s *Suite) parseIndex(raw rawSuite, keys map[string]json.RawMessage) error {
	s.Plugin = raw.Plugin
	switch {
	case s.Plugin == "" && keys["plugin"] != nil:
		return errors.New("plugin must name a test plugin.")
	case s.Kind == "go" && (s.Plugin == "" || s.Plugin == "go"):
		s.Plugin = "go"
	case s.Plugin == "typescript" && raw.Command != nil && raw.Command.List != nil:
	case s.Plugin != "":
		return errors.New("the go plugin needs a Go suite and the typescript plugin needs a command with list and run.")
	}
	if keys["index"] == nil {
		return nil
	}
	if len(raw.Index) == 0 || len(raw.Index) > listLimit {
		return errors.New("index must hold 1 to 64 entries.")
	}
	if raw.Command != nil && raw.Command.Whole != nil {
		return errors.New("an indexed command needs list and run.")
	}
	var entries []map[string]json.RawMessage
	if err := json.Unmarshal(keys["index"], &entries); err != nil {
		return errors.New("each entry must be an object.")
	}
	for i, entry := range raw.Index {
		for key, value := range entries[i] {
			if (key != "paths" && key != "items" && key != "tests") || string(value) == "null" {
				return fmt.Errorf("index entry %d has an invalid field %q.", i+1, key)
			}
		}
		if err := s.checkEntry(entry); err != nil {
			return fmt.Errorf("index entry %d: %w", i+1, err)
		}
	}
	s.Index = raw.Index
	return nil
}

func (s Suite) checkEntry(e Entry) error {
	if len(e.Paths) == 0 || len(e.Items) == 0 {
		return errors.New("each entry needs paths and items.")
	}
	if err := checkPatterns("paths", e.Paths); err != nil {
		return err
	}
	if err := checkStrings("tests", e.Tests, exactFile); err != nil {
		return err
	}
	return checkStrings("items", e.Items, func(item string) bool {
		switch s.Kind {
		case "go":
			pkg, name, ok := strings.Cut(item, " ")
			return ok && exactFile(pkg) && !strings.ContainsAny(pkg, " \t") &&
				token.IsIdentifier(name) && (strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Example"))
		case "playwright", "pytest":
			return exactFile(item)
		}
		return true
	})
}

func checkStrings(key string, values []string, valid func(string) bool) error {
	if len(values) > listLimit {
		return fmt.Errorf("%s holds at most %d values.", key, listLimit)
	}
	seen := make(map[string]bool)
	for _, value := range values {
		if !validText(value, 1024) || strings.TrimSpace(value) == "" ||
			strings.IndexFunc(value, unicode.IsControl) != -1 || seen[value] || !valid(value) {
			return fmt.Errorf("%s holds an invalid or repeated value %q.", key, value)
		}
		seen[value] = true
	}
	return nil
}

func checkPatterns(key string, patterns []string) error {
	includes := false
	err := checkStrings(key, patterns, func(pattern string) bool {
		matcher, exclude := pathPattern(pattern)
		includes = includes || !exclude
		switch {
		case strings.HasPrefix(pattern, ":("):
			_, pattern, _ = strings.Cut(pattern, ")")
		case strings.HasPrefix(pattern, ":!"), strings.HasPrefix(pattern, ":^"), strings.HasPrefix(pattern, ":/"):
			pattern = pattern[2:]
		}
		return matcher != nil && pattern != "" && !strings.HasPrefix(pattern, "/") &&
			!strings.Contains("/"+pattern+"/", "/../")
	})
	if err == nil && len(patterns) != 0 && !includes {
		return fmt.Errorf("%s needs at least one inclusion pattern.", key)
	}
	return err
}

func exactFile(name string) bool {
	return name != "." && fs.ValidPath(name) && !strings.ContainsAny(name, ":*?[]\\")
}

// RunnerText projects a parsed definition onto the runner's existing strict schema.
// The stored evidence and digest always use the original, approved text.
func RunnerText(text string) (string, error) {
	var runner struct {
		Suites []map[string]json.RawMessage `json:"suites"`
	}
	if err := json.Unmarshal([]byte(text), &runner); err != nil {
		return "", err
	}
	for _, suite := range runner.Suites {
		delete(suite, "index")
		delete(suite, "plugin")
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(runner); err != nil {
		return "", err
	}
	return strings.TrimSpace(buf.String()), nil
}
