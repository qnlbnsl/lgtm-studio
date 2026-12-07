// Package gitenv composes the environment of one Git command: settings through GIT_CONFIG_COUNT,
// and a token that a credential helper reads from an inherited pipe for that command only.
package gitenv

import (
	"os"
	"strconv"
	"strings"
)

// Setting is one Git setting, as `git -c key=value` would give it.
type Setting struct {
	Key, Value string
}

// maxConfigCount bounds the count that AppendConfig accepts from an environment. Git itself has no
// smaller limit, but a larger count would mean a broken environment.
const maxConfigCount = 1 << 16

// AppendConfig returns a copy of env with the settings added through GIT_CONFIG_COUNT,
// GIT_CONFIG_KEY_<n> and GIT_CONFIG_VALUE_<n>. Settings that env already holds this way keep their
// numbers, and the new ones follow them, so a new setting wins over an earlier one of the same key.
// A nil env means the client's own environment.
//
// A count in env that is not a number, or that names a key or value env does not hold, is
// dropped with every numbered key and value, because Git would refuse to run with it.
func AppendConfig(env []string, settings ...Setting) []string {
	if env == nil {
		env = os.Environ()
	}
	count, ok := configCount(env)
	result := make([]string, 0, len(env)+2*len(settings)+1)
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		switch {
		case name == "GIT_CONFIG_COUNT":
			continue
		case numberedSetting(name, count, ok):
			continue
		}
		result = append(result, entry)
	}
	if !ok {
		count = 0
	}
	for _, setting := range settings {
		n := strconv.Itoa(count)
		result = append(result, "GIT_CONFIG_KEY_"+n+"="+setting.Key, "GIT_CONFIG_VALUE_"+n+"="+setting.Value)
		count++
	}
	if count > 0 {
		result = append(result, "GIT_CONFIG_COUNT="+strconv.Itoa(count))
	}
	return result
}

// numberedSetting reports a GIT_CONFIG_KEY_<n> or GIT_CONFIG_VALUE_<n> that Git would not read: any of
// them when the count is broken, and a number at or above a valid count.
func numberedSetting(name string, count int, valid bool) bool {
	n, numbered := strings.CutPrefix(name, "GIT_CONFIG_KEY_")
	if !numbered {
		n, numbered = strings.CutPrefix(name, "GIT_CONFIG_VALUE_")
	}
	if !numbered {
		return false
	}
	if !valid {
		return true
	}
	i, err := strconv.Atoi(n)
	return err != nil || i >= count || strconv.Itoa(i) != n
}

// configCount reads the last GIT_CONFIG_COUNT of env, which is the one a program sees. It reports
// false when the count is not a number or a numbered key or value is missing.
func configCount(env []string) (int, bool) {
	value, found := lookup(env, "GIT_CONFIG_COUNT")
	if !found {
		return 0, true
	}
	if value == "" {
		return 0, true
	}
	count, err := strconv.Atoi(value)
	if err != nil || count < 0 || count > maxConfigCount {
		return 0, false
	}
	for i := range count {
		n := strconv.Itoa(i)
		if _, ok := lookup(env, "GIT_CONFIG_KEY_"+n); !ok {
			return 0, false
		}
		if _, ok := lookup(env, "GIT_CONFIG_VALUE_"+n); !ok {
			return 0, false
		}
	}
	return count, true
}

// lookup returns the last value of name in env, as os/exec passes only the last of duplicates.
func lookup(env []string, name string) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		if value, ok := strings.CutPrefix(env[i], name+"="); ok {
			return value, true
		}
	}
	return "", false
}

// Lookup returns the last value of name in env, and whether env holds it.
func Lookup(env []string, name string) (string, bool) { return lookup(env, name) }

// Settings returns the settings that env gives Git through GIT_CONFIG_COUNT, in their order. A
// broken count gives none, as Git would refuse to run with it.
func Settings(env []string) []Setting {
	count, ok := configCount(env)
	if !ok || count == 0 {
		return nil
	}
	settings := make([]Setting, 0, count)
	for i := range count {
		n := strconv.Itoa(i)
		key, _ := lookup(env, "GIT_CONFIG_KEY_"+n)
		value, _ := lookup(env, "GIT_CONFIG_VALUE_"+n)
		settings = append(settings, Setting{Key: key, Value: value})
	}
	return settings
}

// WithoutConfig returns a copy of env without GIT_CONFIG_COUNT and every numbered key and value.
func WithoutConfig(env []string) []string {
	result := make([]string, 0, len(env))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if name == "GIT_CONFIG_COUNT" || numberedSetting(name, 0, false) {
			continue
		}
		result = append(result, entry)
	}
	return result
}
