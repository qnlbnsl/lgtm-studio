package importpaths

import "testing"

func TestMayDrawScreen(t *testing.T) {
	for file, want := range map[string]bool{
		"app/page.js":                      true,
		"apps/web/app/orders/[id]/page.js": true,
		"src/app/layout.js":                true,
		"app/orders/page.tsx":              true,
		"app/docs/page.mdx":                true,
		"pages/orders.js":                  true,
		"app/api/orders/route.js":          false,
		"app/orders/page.test.js":          false,
		"lib/page.js":                      false,
		"app/orders/format.js":             false,
	} {
		if got := MayDrawScreen(file); got != want {
			t.Errorf("MayDrawScreen(%q) is %t, want %t.", file, got, want)
		}
	}
}

func TestFingerprints(t *testing.T) {
	packed := Fingerprints([]string{"b.tsx", "a.tsx", "b.tsx"})
	if len(packed) != 8 || !HasFingerprint(packed, "a.tsx") || !HasFingerprint(packed, "b.tsx") || HasFingerprint(packed, "c.tsx") {
		t.Errorf("The packed paths %x do not hold exactly the two files.", packed)
	}
	if packed := Fingerprints(nil); packed == nil || HasFingerprint(packed, "a.tsx") {
		t.Errorf("No files pack to %v, want an empty value that is present.", packed)
	}
}
