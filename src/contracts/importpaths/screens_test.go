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
