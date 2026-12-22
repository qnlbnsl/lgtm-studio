package gitenv

import (
	"slices"
	"testing"
)

func TestAppendConfigStartsACount(t *testing.T) {
	t.Parallel()
	got := AppendConfig([]string{"PATH=/bin"}, Setting{"gpg.format", "ssh"}, Setting{"commit.gpgSign", "true"})
	want := []string{"PATH=/bin", "GIT_CONFIG_KEY_0=gpg.format", "GIT_CONFIG_VALUE_0=ssh",
		"GIT_CONFIG_KEY_1=commit.gpgSign", "GIT_CONFIG_VALUE_1=true", "GIT_CONFIG_COUNT=2"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestAppendConfigFollowsAnExistingCount(t *testing.T) {
	t.Parallel()
	env := []string{"GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=commit.gpgSign", "GIT_CONFIG_VALUE_0=false",
		"GIT_CONFIG_KEY_1=tag.gpgSign", "GIT_CONFIG_VALUE_1=false", "GIT_CONFIG_KEY_7=stale", "GIT_CONFIG_VALUE_7=x", "HOME=/h"}
	got := AppendConfig(env, Setting{"commit.gpgSign", "true"})
	want := []string{"GIT_CONFIG_KEY_0=commit.gpgSign", "GIT_CONFIG_VALUE_0=false",
		"GIT_CONFIG_KEY_1=tag.gpgSign", "GIT_CONFIG_VALUE_1=false", "HOME=/h",
		"GIT_CONFIG_KEY_2=commit.gpgSign", "GIT_CONFIG_VALUE_2=true", "GIT_CONFIG_COUNT=3"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if !slices.Equal(env[:1], []string{"GIT_CONFIG_COUNT=2"}) {
		t.Fatal("AppendConfig changed its argument.")
	}
}

func TestAppendConfigDropsABrokenCount(t *testing.T) {
	t.Parallel()
	for name, env := range map[string][]string{
		"not a number":  {"GIT_CONFIG_COUNT=two", "GIT_CONFIG_KEY_0=a.b", "GIT_CONFIG_VALUE_0=c"},
		"missing value": {"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=a.b"},
		"negative":      {"GIT_CONFIG_COUNT=-1"},
	} {
		got := AppendConfig(env, Setting{"x.y", "z"})
		want := []string{"GIT_CONFIG_KEY_0=x.y", "GIT_CONFIG_VALUE_0=z", "GIT_CONFIG_COUNT=1"}
		if !slices.Equal(got, want) {
			t.Fatalf("%s: got %q, want %q", name, got, want)
		}
	}
	if got := AppendConfig([]string{"GIT_CONFIG_COUNT=0", "A=b"}); !slices.Equal(got, []string{"A=b"}) {
		t.Fatalf("An empty append kept %q.", got)
	}
}

func TestSettingsAndWithoutConfig(t *testing.T) {
	t.Parallel()
	env := AppendConfig([]string{"A=b"}, Setting{"x.y", "1"}, Setting{"x.z", "two=2"})
	if got := Settings(env); !slices.Equal(got, []Setting{{"x.y", "1"}, {"x.z", "two=2"}}) {
		t.Fatalf("Settings = %q", got)
	}
	if got := WithoutConfig(env); !slices.Equal(got, []string{"A=b"}) {
		t.Fatalf("WithoutConfig = %q", got)
	}
	if got := Settings([]string{"GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=a.b", "GIT_CONFIG_VALUE_0=c"}); got != nil {
		t.Fatalf("A broken count gave %q.", got)
	}
}
