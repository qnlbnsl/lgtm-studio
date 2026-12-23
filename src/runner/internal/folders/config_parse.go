package folders

import (
	"bytes"
	"strings"
)

// folderConfigEntry is one setting of a Git configuration file, in the spelling that
// `git config --list` prints: the section and the key in lower case, a subsection as written.
// The value is nil for a key that is written without an equals sign.
type folderConfigEntry struct {
	key   string
	value *string
}

// parseFolderConfig reads a Git configuration file inside the client, so that a credential in
// the file never reaches the memory of another process. It follows the rules of Git's own
// reader in config.c and refuses every file that Git refuses. It also refuses a file with a NUL
// byte, which Git would read in its own odd way. Includes are not followed; an include is an
// ordinary setting here.
func parseFolderConfig(data []byte) ([]folderConfigEntry, error) {
	if bytes.IndexByte(data, 0) >= 0 {
		return nil, errFolderUnreadable
	}
	p := configParser{data: data}
	if bom := []byte("\xef\xbb\xbf"); bytes.HasPrefix(data, bom) {
		p.pos = len(bom)
	} else if len(data) > 0 && data[0] == bom[0] {
		// Git does not accept a partial byte order mark.
		return nil, errFolderUnreadable
	}
	var entries []folderConfigEntry
	section := ""
	comment := false
	for {
		c := p.next()
		if c == '\n' {
			if p.eof {
				return entries, nil
			}
			comment = false
			continue
		}
		if comment || configSpace(c) {
			continue
		}
		if c == '#' || c == ';' {
			comment = true
			continue
		}
		if c == '[' {
			name, ok := p.sectionName()
			if !ok || name == "" {
				return nil, errFolderUnreadable
			}
			section = name + "."
			continue
		}
		if !configAlpha(c) {
			return nil, errFolderUnreadable
		}
		entry, ok := p.setting(section, c)
		if !ok {
			return nil, errFolderUnreadable
		}
		entries = append(entries, entry)
	}
}

type configParser struct {
	data []byte
	pos  int
	eof  bool
}

// next returns the next character as Git's get_next_char does: a carriage return before a line
// feed is dropped, and the end of the data reads as a line feed with eof set.
func (p *configParser) next() byte {
	if p.pos >= len(p.data) {
		p.eof = true
		return '\n'
	}
	c := p.data[p.pos]
	p.pos++
	if c == '\r' && p.pos < len(p.data) && p.data[p.pos] == '\n' {
		p.pos++
		c = '\n'
	}
	return c
}

// sectionName reads a section header after its opening bracket, as Git's get_base_var and
// get_extended_base_var do.
func (p *configParser) sectionName() (string, bool) {
	var name strings.Builder
	for {
		c := p.next()
		if p.eof {
			return "", false
		}
		if c == ']' {
			return name.String(), true
		}
		if configSpace(c) {
			return p.subsection(&name, c)
		}
		if !configKeyChar(c) && c != '.' {
			return "", false
		}
		name.WriteByte(configLower(c))
	}
}

func (p *configParser) subsection(name *strings.Builder, c byte) (string, bool) {
	for {
		if c == '\n' {
			return "", false
		}
		c = p.next()
		if !configSpace(c) {
			break
		}
	}
	if c != '"' {
		return "", false
	}
	name.WriteByte('.')
	for {
		c := p.next()
		if c == '\n' {
			return "", false
		}
		if c == '"' {
			break
		}
		if c == '\\' {
			if c = p.next(); c == '\n' {
				return "", false
			}
		}
		name.WriteByte(c)
	}
	if p.next() != ']' {
		return "", false
	}
	return name.String(), true
}

// setting reads one key and its value, as Git's get_value and parse_value do. first is the
// key's first character, which the caller has read.
func (p *configParser) setting(section string, first byte) (folderConfigEntry, bool) {
	var key strings.Builder
	key.WriteString(section)
	key.WriteByte(configLower(first))
	var c byte
	for {
		c = p.next()
		if p.eof || !configKeyChar(c) {
			break
		}
		key.WriteByte(configLower(c))
	}
	for c == ' ' || c == '\t' {
		c = p.next()
	}
	entry := folderConfigEntry{key: key.String()}
	if c == '\n' {
		return entry, true
	}
	if c != '=' {
		return entry, false
	}
	value, ok := p.value()
	if !ok {
		return entry, false
	}
	entry.value = &value
	return entry, true
}

func (p *configParser) value() (string, bool) {
	var value strings.Builder
	quote, comment := false, false
	// trim is the length without the run of unquoted spaces at the end, or 0 when no such run
	// is open.
	trim := 0
	for {
		c := p.next()
		if c == '\n' {
			if quote {
				return "", false
			}
			out := value.String()
			if trim > 0 {
				out = out[:trim]
			}
			return out, true
		}
		if comment {
			continue
		}
		if configSpace(c) && !quote {
			if trim == 0 {
				trim = value.Len()
			}
			if value.Len() > 0 {
				value.WriteByte(c)
			}
			continue
		}
		if !quote && (c == ';' || c == '#') {
			comment = true
			continue
		}
		trim = 0
		if c == '\\' {
			switch c = p.next(); c {
			case '\n':
				continue
			case 't':
				c = '\t'
			case 'b':
				c = '\b'
			case 'n':
				c = '\n'
			case '\\', '"':
			default:
				return "", false
			}
			value.WriteByte(c)
			continue
		}
		if c == '"' {
			quote = !quote
			continue
		}
		value.WriteByte(c)
	}
}

// configSpace is Git's isspace: a space, a tab, a line feed or a carriage return.
func configSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

func configAlpha(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func configKeyChar(c byte) bool {
	return configAlpha(c) || c >= '0' && c <= '9' || c == '-'
}

func configLower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}
