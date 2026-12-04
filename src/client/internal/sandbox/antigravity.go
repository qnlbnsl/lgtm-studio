package sandbox

import (
	"errors"
	"os"
	"path/filepath"
)

// The names are the documented workspace customization roots and aliases. Git's
// checkout root is the highest scope the program searches.
var antigravityWorkspaceEntries = []string{
	".agents", ".agent", "_agents", "_agent", ".gemini",
	"AGENTS.md", "GEMINI.md", "mcp_config.json",
}

func (p *Plan) addAntigravityPathFilter(spec Spec) error {
	workspace := spec.AgentFolder
	entry := HiddenEntry(spec.StateFolder)
	for dir := workspace; ; dir = filepath.Dir(dir) {
		for _, name := range antigravityWorkspaceEntries {
			path := filepath.Join(dir, name)
			info, err := os.Lstat(path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			// A Linux bind can follow a workspace link. Refuse that workspace view
			// so the mount can never open a planted link or its target.
			switch {
			case info.IsDir():
				p.Rows = append(p.Rows, Row{Kind: RowTmpfs, Target: path}, Row{Kind: RowRemountRO, Target: path})
			case info.Mode().IsRegular():
				if err := prepareHiddenEntry(entry); err != nil {
					return err
				}
				p.bind(path, entry, false)
			default:
				return errors.New("sandbox: Antigravity customization path is not a file or directory")
			}
			p.Hidden = append(p.Hidden, path)
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil || filepath.Dir(dir) == dir {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		// Parents without a repository are outside the workspace's discovery scope.
		found := false
		for parent := filepath.Dir(dir); parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
			if _, err := os.Lstat(filepath.Join(parent, ".git")); err == nil {
				found = true
				break
			}
		}
		if !found {
			break
		}
	}
	for _, rel := range []string{
		".gemini/antigravity-cli/settings.json", ".gemini/config",
		".gemini/AGENTS.md", ".gemini/GEMINI.md", ".gemini/skills", ".gemini/antigravity-cli/skills",
	} {
		path := filepath.Join(spec.HarnessFolder, rel)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
			return errors.New("sandbox: Antigravity managed path is invalid")
		}
		p.bind(path, path, false)
		p.Protected = append(p.Protected, path)
	}
	return nil
}
