package signins

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
)

const maxAntigravityPairBytes = 24000

// validAntigravityPair decodes the envelope while keeping the two vendor files opaque.
func validAntigravityPair(document []byte) bool {
	decoder := json.NewDecoder(bytes.NewReader(document))
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return false
	}
	var seenToken, seenScope, fileStorage bool
	var total int
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return false
		}
		switch key {
		case "file_oauth_token", "oauth_token":
			fileStorage = key == "file_oauth_token"
			if seenToken {
				return false
			}
			seenToken = true
		case "credential_user_scope":
			if seenScope {
				return false
			}
			seenScope = true
		default:
			return false
		}
		value, err := decoder.Token()
		encoded, ok := value.(string)
		if err != nil || !ok || encoded == "" {
			return false
		}
		decoded, err := base64.StdEncoding.Strict().DecodeString(encoded)
		size := len(decoded)
		// Strict decoding checks pad bits but permits line breaks. The encoded size
		// also excludes those line breaks and requires standard padding.
		valid := err == nil && size > 0 && len(encoded) == base64.StdEncoding.EncodedLen(size)
		clear(decoded)
		if !valid {
			return false
		}
		total += size
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim('}') {
		return false
	}
	_, err := decoder.Token()
	return seenToken && (fileStorage != seenScope) && total <= maxAntigravityPairBytes && errors.Is(err, io.EOF)
}
