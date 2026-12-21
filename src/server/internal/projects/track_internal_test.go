package projects

import "testing"

// TestTrackedLinkRules checks which links can be tracked, the name each gives, and that the two
// forms of an SSH link to one repository compare equal while the user name stays in the clone link.
func TestTrackedLinkRules(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ link, origin, name string }{
		{"https://github.com/owner/tool.git", "https://github.com/owner/tool.git", "tool"},
		{"HTTPS://Example.TEST/group/sub/tool/", "https://example.test/group/sub/tool/", "tool"},
		{"git@github.com:owner/tool.git", "ssh://github.com/owner/tool.git", "tool"},
		{"ssh://git@github.com/owner/tool.git", "ssh://github.com/owner/tool.git", "tool"},
		{"example.test:/srv/tool", "ssh://example.test/srv/tool", "tool"},
	} {
		got, ok := parseTrackedLink(tt.link)
		if !ok || got.origin != tt.origin || got.name != tt.name || got.clone != tt.link {
			t.Errorf("The link %q gave (%+v, %t), want the origin %q, the name %q and the link kept.",
				tt.link, got, ok, tt.origin, tt.name)
		}
	}
	for _, link := range []string{
		"",
		"https://owner:secret@github.com/owner/tool.git",
		"git:secret@github.com:owner/tool.git",
		"http://github.com/owner/tool.git",
		"file:///srv/tool.git",
		"/srv/tool.git",
		"C:tool",
		"https://github.com/owner/.git",
		"https://github.com/owner/to ol.git",
		"https://github.com/",
		"git@github.com:",
	} {
		if got, ok := parseTrackedLink(link); ok {
			t.Errorf("The link %q must be refused, got %+v.", link, got)
		}
	}
}
