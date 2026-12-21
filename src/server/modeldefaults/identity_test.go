package modeldefaults

import "testing"

func TestVersionedAdapterIdentity(t *testing.T) {
	t.Parallel()
	l := shipped(t)
	for _, family := range []string{"opus", "sonnet", "haiku"} {
		canonical := "claude-" + family + "-5-5"
		if h, ok := l.AdvertisedIdentity("claude", "0.113.0", family); !ok || h.ModelID != canonical || h.Canonical != canonical {
			t.Fatalf("The pinned %s alias is unmapped: %v", family, h)
		}
		for _, version := range []string{"", "0.112.0", "0.114.0"} {
			if _, ok := l.AdvertisedIdentity("claude", version, family); ok {
				t.Fatalf("The %s alias was approved for unknown adapter version %q.", family, version)
			}
			if h, ok := l.AdvertisedIdentity("claude", version, canonical); !ok || h.Canonical != canonical {
				t.Fatal("An exact approved identifier was refused.")
			}
		}
	}
	for _, id := range []string{"default", "unknown", "opus-fast"} {
		if _, ok := l.AdvertisedIdentity("claude", "0.113.0", id); ok {
			t.Fatalf("An unverified identifier was approved: %s", id)
		}
	}
	for _, harness := range []string{"codex", "antigravity"} {
		for _, h := range l.HarnessModels {
			if h.Harness == harness {
				if got, ok := l.AdvertisedIdentity(harness, "fixture", h.ModelID); !ok || got.Canonical != h.Canonical {
					t.Fatalf("An exact %s identifier lost its mapping: %v", harness, h)
				}
			}
		}
		if _, ok := l.AdvertisedIdentity(harness, "0.113.0", "opus"); ok {
			t.Fatal("A Claude alias crossed harnesses.")
		}
	}
}
