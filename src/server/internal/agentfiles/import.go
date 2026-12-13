package agentfiles

import (
	"context"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/managedfiles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ImportDocuments gives a harness settings import the Agent Files reader and document rules.
type ImportDocuments struct{}

func (ImportDocuments) GlobalDocument(ctx context.Context, tx *store.ReadTx, harness string) (string, uint64, error) {
	level, err := readLevel(ctx, tx, LevelRef{})
	if err != nil {
		return "", 0, err
	}
	return documentOf(level, harness).GetText(), level.GetRevision(), nil
}

func (ImportDocuments) ParseDocument(harness, text string, maxBytes int) (map[string]any, error) {
	if len(text) > maxBytes || !utf8.ValidString(text) {
		return nil, invalid("The document must be UTF-8 of at most %d bytes.", maxBytes)
	}
	return decodeDocument(harness, text)
}

func (ImportDocuments) ReservedKey(harness string, path []string) bool {
	if harness == HarnessAntigravity && len(path) == 1 {
		return !managedfiles.AntigravitySetting(path[0])
	}
	return isReservedPath(harness, path)
}

func (ImportDocuments) FormatDocument(harness string, table map[string]any) (string, error) {
	if harness == HarnessCodex {
		return writeTOML(table), nil
	}
	return string(marshalJSON(table)), nil
}
