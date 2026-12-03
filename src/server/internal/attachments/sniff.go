package attachments

import (
	"net/http"
	"strings"
	"unicode/utf8"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// sniffBytes is how many of the first bytes decide a file's type.
const sniffBytes = 512

// heicBrands are the brands at bytes 4 to 11 of a High Efficiency Image Container photo.
var heicBrands = map[string]bool{"ftypheic": true, "ftypheix": true, "ftyphevc": true, "ftypmif1": true}

// rasterTypes are the four picture types that the page draws.
var rasterTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// Sniff finds a file's type and kind from its first bytes, and never from its name or a declared
// type. A HEIC photo is a file of the type image/heic, because the server decodes no image. The
// type has no parameters: "text/html; charset=utf-8" is stored as "text/html". The client checks a
// fetched file by the same rule.
func Sniff(head []byte) (string, webv1.AttachmentKind) {
	head = head[:min(len(head), sniffBytes)]
	if len(head) >= 12 && heicBrands[string(head[4:12])] {
		return "image/heic", webv1.AttachmentKind_ATTACHMENT_KIND_FILE
	}
	mediaType, _, _ := strings.Cut(http.DetectContentType(head), ";")
	mediaType = strings.TrimSpace(mediaType)
	if rasterTypes[mediaType] {
		return mediaType, webv1.AttachmentKind_ATTACHMENT_KIND_IMAGE
	}
	return mediaType, webv1.AttachmentKind_ATTACHMENT_KIND_FILE
}

// nameLimit is the largest display name in bytes.
const nameLimit = 255

// MaskName turns the name that the page sent into display text. It keeps the last element after
// every slash and backslash, replaces each control character and zero byte with "_", and cuts the
// result to 255 bytes at a whole character. It returns false for a name that is not valid UTF-8 or
// whose last element is empty.
func MaskName(name string) (string, bool) {
	if !utf8.ValidString(name) {
		return "", false
	}
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return '_'
		}
		return r
	}, name)
	if len(name) > nameLimit {
		end := nameLimit
		for end > 0 && !utf8.RuneStart(name[end]) {
			end--
		}
		name = name[:end]
	}
	return name, name != ""
}
