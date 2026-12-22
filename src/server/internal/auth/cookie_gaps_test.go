package auth

import (
	"net/http/httptest"
	"testing"
)

// Issue 1651, point 3: the server never sets a quoted value, so a quoted value is a second
// spelling of the token and is refused.
func TestQuotedCookieValueIsRefused(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Cookie", CookieName+`="`+cookieToken+`"`)
	if got, ok := ReadCookie(r, plainMode); ok || got != "" {
		t.Fatalf("ReadCookie = %q, %v, want the quoted value refused", got, ok)
	}
}
