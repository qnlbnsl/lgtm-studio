package harness

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// The owner's own settings of a harness are read for the machine call ReadOwnSettings, the last
// step of an installation (stage 2, part 10, rules 53c to 53f). The server leaves out the reserved
// keys and every value under env and headers before it shows the document.

// OwnSettingsLimit is the most bytes of the owner's own settings that the machine reads.
const OwnSettingsLimit = 65536

// The refusals of ReadOwnSettings.
var (
	ErrOwnSettingsHarness    = errors.New("harness: no settings file is known for this harness")
	ErrOwnSettingsTooLarge   = errors.New("harness: the settings file is larger than 64 KiB")
	ErrOwnSettingsUnreadable = errors.New("harness: the settings file cannot be read")
)

// OwnSettings is the owner's own settings file of a harness. Source is the file's path under the
// home folder, in slashes, so that no home folder leaves the machine.
type OwnSettings struct {
	Found    bool
	Document []byte
	Source   string
}

// ownSettingsSources are the settings files of the pinned releases under the owner's home folder.
// Claude Code reads settings.json of ~/.claude, Codex reads config.toml of ~/.codex, Antigravity reads
// settings.json under .gemini/antigravity-cli, and the Cursor agent reads cli-config.json of ~/.cursor on Linux and
// macOS. The machine reads the default folders only: the owner's variables that move them, such
// as CLAUDE_CONFIG_DIR, belong to the owner's shell and not to the client's service.
var ownSettingsSources = map[Name]string{
	Claude:      ".claude/settings.json",
	Codex:       ".codex/config.toml",
	Antigravity: ".gemini/antigravity-cli/settings.json",
	Cursor:      ".cursor/cli-config.json",
}

// OwnSettingsSource returns the owner's settings file of a harness under the home folder.
func OwnSettingsSource(name string) (string, bool) {
	source, ok := ownSettingsSources[Name(name)]
	return source, ok
}

// ReadOwnSettings reads the owner's own settings file of a harness under home, at most
// OwnSettingsLimit bytes. A missing file is not found and no error. A file that is a link is read
// through it, because owners often keep these files in a folder of their own. A file that is not
// regular, or cannot be opened, is ErrOwnSettingsUnreadable.
func ReadOwnSettings(home, name string) (OwnSettings, error) {
	source, ok := OwnSettingsSource(name)
	if !ok {
		return OwnSettings{}, ErrOwnSettingsHarness
	}
	own := OwnSettings{Source: source}
	if !filepath.IsAbs(home) {
		return own, ErrOwnSettingsUnreadable
	}
	file, err := os.Open(filepath.Join(home, filepath.FromSlash(source)))
	if errors.Is(err, fs.ErrNotExist) {
		return own, nil
	}
	if err != nil {
		return own, ErrOwnSettingsUnreadable
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return own, ErrOwnSettingsUnreadable
	}
	if info.Size() > OwnSettingsLimit {
		return own, ErrOwnSettingsTooLarge
	}
	document, err := io.ReadAll(io.LimitReader(file, OwnSettingsLimit+1))
	if err != nil {
		return own, ErrOwnSettingsUnreadable
	}
	if len(document) > OwnSettingsLimit {
		return own, ErrOwnSettingsTooLarge
	}
	own.Found, own.Document = true, document
	return own, nil
}
