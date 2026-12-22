package importscope

import (
	"regexp"
	"strings"
)

const (
	Design  = "Record design sources"
	Screens = "Record sample-data mockups"
)

var cleanup = regexp.MustCompile(`(?i)^(?:remove|delete|purge|clean[ -]?up|discard|drop|tidy|prune|erase)\b`)

func Cleanup(text string) bool { return cleanup.MatchString(strings.TrimSpace(text)) }
