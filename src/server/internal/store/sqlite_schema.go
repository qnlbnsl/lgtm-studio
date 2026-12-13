package store

import "strings"

// These are the non-ASCII uppercase mappings which contribute ASCII
// characters to the repository identifier in projects/0015_identifiers.
var sqliteUppercase = strings.NewReplacer(
	"ı", "I", "ſ", "S", "ß", "SS", "ﬀ", "FF", "ﬁ", "FI", "ﬂ", "FL",
	"ﬃ", "FFI", "ﬄ", "FFL", "ﬅ", "ST", "ﬆ", "ST", "ŉ", "-N", "ǰ", "J-",
	"ẖ", "H-", "ẗ", "T-", "ẘ", "W-", "ẙ", "Y-", "ẚ", "A-",
)

func sqliteRepositoryPair(name string) string {
	words := strings.FieldsFunc(sqliteUppercase.Replace(name), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	})
	if len(words) == 0 {
		return "XX"
	}
	if len(words) == 1 {
		return strings.ToUpper((words[0] + "X")[:2])
	}
	return strings.ToUpper(words[0][:1] + words[1][:1])
}

// sqliteIdentifierLetters produces A through Z, followed by AA through AZ, and so on.
func sqliteIdentifierLetters(n int64) string {
	var letters [14]byte
	i := len(letters)
	for n > 0 {
		n--
		i--
		letters[i] = 'A' + byte(n%26)
		n /= 26
	}
	return string(letters[i:])
}
