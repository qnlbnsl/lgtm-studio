package main

// The stand-in's part of the paired checks of guardrail files and harness settings (stage 2,
// part 10, docs/specs/2026-12-02-guardrail-files-design.md, checks H1 to H8, H13 to H15, H17 and
// H18).
//
// A start's configuration may hold the object agent_files. The stand-in then reports, when the
// client opens or reopens its session, what the harness received:
//
//   - the harness folder, CLAUDE_CONFIG_DIR for Claude Code, CODEX_HOME for Codex and
//     CURSOR_CONFIG_DIR for Cursor, with each regular file in it: its path, its permission bits,
//     its size, its SHA-256 digest, and its text when the file is at most agentFilesTextLimit bytes;
//   - the environment that its agent's commands inherit, sorted;
//   - the method that opened the session, and the setting sources that the opening request named.
//
// Claude Code reads the hooks of each setting source that the opening request names: the source
// user reads settings.json of CLAUDE_CONFIG_DIR, the source project reads .claude/settings.json of
// the working folder, and the source local reads .claude/settings.local.json there. The stand-in
// runs the commands of each SessionStart hook of those files in the working folder, as Claude Code
// does when a session begins, and names them in the report.
//
// The start report of Claude Code lists the skills that its folder holds under skills, as Claude
// Code lists the skills that it loaded. Without agent_files the stand-in lists none, as before.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// agentFilesTextLimit bounds the text of one file in the report. A larger file is named with its
// digest only.
const agentFilesTextLimit = 64 << 10

// agentFilesHookLimit bounds how long one hook command may run.
const agentFilesHookLimit = 10 * time.Second

// agentFilesConfig is the part of a start's configuration that the checks of agent files add.
type agentFilesConfig struct {
	AgentFiles *struct {
		// Report names the file into which the stand-in writes what it received.
		Report string `json:"report"`
	} `json:"agent_files"`
	Install *agentFilesInstall `json:"install_fixture"`
}

// agentFilesInstall supplies the scripted parts of an installation for checks H12 and H16.
// Release is written by the check after it observes the client reporting progress.
type agentFilesInstall struct {
	Program   string `json:"program"`
	Version   string `json:"version"`
	Release   string `json:"release"`
	Companion string `json:"companion"`
	Cache     []struct {
		Folder  string           `json:"folder"`
		Members map[string]int64 `json:"members"`
	} `json:"cache"`
}

// agentFilesReport is what the stand-in writes into its report.
type agentFilesReport struct {
	Method         string          `json:"method"`
	Folder         string          `json:"folder"`
	Files          []agentFileSeen `json:"files"`
	Environment    []string        `json:"environment"`
	SettingSources []string        `json:"setting_sources"`
	Hooks          []string        `json:"hooks"`
}

// agentFileSeen is one regular file of the harness folder.
type agentFileSeen struct {
	Path   string `json:"path"`
	Mode   uint32 `json:"mode"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Text   string `json:"text,omitempty"`
}

// agentFiles holds the part's state for this process.
var agentFiles struct {
	mu     sync.Mutex
	report string
	folder string
	// notClaude marks a start of Codex or Cursor, which runs no hook of Claude Code.
	notClaude bool
}

// agentFilesStart reads the agent files part of the configuration at path.
func agentFilesStart(path string, cfg *config) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var parsed agentFilesConfig
	if json.Unmarshal(data, &parsed) != nil {
		return
	}
	if parsed.Install != nil {
		if err := parsed.Install.publish(); err != nil {
			os.Exit(exitCode(err))
		}
	}
	if parsed.AgentFiles == nil || parsed.AgentFiles.Report == "" {
		return
	}
	agentFiles.mu.Lock()
	defer agentFiles.mu.Unlock()
	agentFiles.report = parsed.AgentFiles.Report
	agentFiles.notClaude = cfg.Codex
	switch cursor := os.Getenv("CURSOR_CONFIG_DIR"); {
	case cfg.Codex:
		agentFiles.folder = signInCodexHome()
	case cursor != "":
		// A Cursor start reads its cli-config.json and mcp.json from its own folder, and runs no
		// hook of Claude Code.
		agentFiles.folder, agentFiles.notClaude = cursor, true
	default:
		agentFiles.folder = os.Getenv("CLAUDE_CONFIG_DIR")
	}
}

func (install *agentFilesInstall) publish() error {
	// A rescan can run more descriptions of the newly installed harness. The completed
	// installation already has its probe or companion in place by then.
	marker := install.Companion
	if marker == "" {
		marker = install.Program
	}
	if _, err := os.Stat(marker); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ticks := time.NewTicker(20 * time.Millisecond)
	defer ticks.Stop()
	for {
		if _, err := os.Stat(install.Release); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		select {
		case <-ctx.Done():
			return errors.New("The check did not release the scripted installation.")
		case <-ticks.C:
		}
	}
	for _, entry := range install.Cache {
		if err := os.MkdirAll(entry.Folder, 0o700); err != nil {
			return err
		}
		for name, size := range entry.Members {
			path := filepath.Join(entry.Folder, name)
			if err := os.WriteFile(path, nil, 0o700); err != nil {
				return err
			}
			if err := os.Truncate(path, size); err != nil {
				return err
			}
			if err := os.Chmod(path, 0o500); err != nil {
				return err
			}
		}
		if err := os.Chmod(entry.Folder, 0o500); err != nil {
			return err
		}
	}
	if install.Program != "" {
		version := strings.ReplaceAll(install.Version, "'", "'\"'\"'")
		probe := []byte("#!/bin/sh\nprintf '%s\\n' '" + version + "'\n")
		if err := os.WriteFile(install.Program, probe, 0o700); err != nil {
			return err
		}
	}
	if install.Companion != "" {
		self, err := os.Executable()
		if err != nil {
			return err
		}
		program, err := os.ReadFile(self)
		if err != nil {
			return err
		}
		return os.WriteFile(install.Companion, program, 0o700)
	}
	return nil
}

// agentFilesOpen runs the hooks of the session's setting sources and writes the report, when the
// configuration asked for one. It runs when session/new, session/resume or session/load arrives.
func agentFilesOpen(message frame) {
	agentFiles.mu.Lock()
	report, folder, notClaude := agentFiles.report, agentFiles.folder, agentFiles.notClaude
	agentFiles.mu.Unlock()
	if report == "" {
		return
	}
	var params struct {
		CWD  string `json:"cwd"`
		Meta struct {
			ClaudeCode struct {
				Options struct {
					SettingSources []string `json:"settingSources"`
				} `json:"options"`
			} `json:"claudeCode"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(message.Params, &params)
	seen := agentFilesReport{Method: message.Method, Folder: folder, Files: []agentFileSeen{}, Hooks: []string{},
		SettingSources: params.Meta.ClaudeCode.Options.SettingSources}
	if seen.SettingSources == nil {
		seen.SettingSources = []string{}
	}
	if !notClaude {
		for _, source := range seen.SettingSources {
			var file string
			switch source {
			case "user":
				file = filepath.Join(folder, "settings.json")
			case "project":
				file = filepath.Join(params.CWD, ".claude", "settings.json")
			case "local":
				file = filepath.Join(params.CWD, ".claude", "settings.local.json")
			}
			if file != "" && params.CWD != "" {
				seen.Hooks = append(seen.Hooks, runSessionStartHooks(file, params.CWD)...)
			}
		}
	}
	if folder != "" {
		_ = filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(folder, path)
			digest := sha256.Sum256(data)
			file := agentFileSeen{Path: filepath.ToSlash(rel), Mode: uint32(info.Mode().Perm()), Size: info.Size(),
				SHA256: hex.EncodeToString(digest[:])}
			if len(data) <= agentFilesTextLimit {
				file.Text = string(data)
			}
			seen.Files = append(seen.Files, file)
			return nil
		})
	}
	seen.Environment = os.Environ()
	slices.Sort(seen.Environment)
	if body, err := json.Marshal(seen); err == nil {
		_ = os.WriteFile(report, body, 0o600)
	}
}

// runSessionStartHooks runs the command of each SessionStart hook of a settings file of Claude
// Code in the working folder, and returns the commands it ran.
func runSessionStartHooks(file, cwd string) []string {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if json.Unmarshal(data, &settings) != nil {
		return nil
	}
	var ran []string
	for _, matcher := range settings.Hooks["SessionStart"] {
		for _, hook := range matcher.Hooks {
			if hook.Type != "command" || strings.TrimSpace(hook.Command) == "" {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), agentFilesHookLimit)
			// The agent's search path may not hold sh, so the stand-in names the shell itself.
			command := exec.CommandContext(ctx, "/bin/sh", "-c", hook.Command)
			command.Dir = cwd
			_ = command.Run()
			cancel()
			ran = append(ran, hook.Command)
		}
	}
	return ran
}

// agentFilesSkills returns the skills that the start report of Claude Code lists: the folders
// under skills of CLAUDE_CONFIG_DIR that hold a SKILL.md, when the configuration asked for the
// report, and none otherwise.
func agentFilesSkills() []string {
	agentFiles.mu.Lock()
	report, folder, notClaude := agentFiles.report, agentFiles.folder, agentFiles.notClaude
	agentFiles.mu.Unlock()
	skills := []string{}
	if report == "" || notClaude || folder == "" {
		return skills
	}
	entries, err := os.ReadDir(filepath.Join(folder, "skills"))
	if err != nil {
		return skills
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if info, err := os.Stat(filepath.Join(folder, "skills", entry.Name(), "SKILL.md")); err == nil && info.Mode().IsRegular() {
			skills = append(skills, entry.Name())
		}
	}
	return skills
}
