package signins

import "testing"

func TestAntigravityFileStorageDocument(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{
		`{"file_oauth_token":"YQ=="}`:                                true,
		`{"oauth_token":"YQ=="}`:                                     false,
		`{"file_oauth_token":"YQ==","credential_user_scope":"Yg=="}`: false,
		`{"file_oauth_token":"YQ==","oauth_token":"Yg=="}`:           false,
		`{"oauth_token":"YQ==","credential_user_scope":"Yg=="}`:      true,
	} {
		if validAntigravityPair([]byte(text)) != want {
			t.Fatalf("unexpected validity for fixture %s", text)
		}
	}
}
