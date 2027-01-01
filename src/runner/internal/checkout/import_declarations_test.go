package checkout

import (
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"testing"
)

func TestUISourceMatches(t *testing.T) {
	for _, tc := range []struct {
		file, route, name, data string
		want                    bool
	}{
		{"web/buttons.ts", "", "Button", "export function Button(){}", true},
		{"web/buttons.ts", "", "Button", "export function MyButton(){}", false},
		{"web/routes.ts", "/next", "", "routes=['/next']", true},
		{"web/routes.ts", "/no", "", "routes=['/none']", false},
		{"web/routes.ts", "/users/7?tab=a", "", "path: '/users/:id'", true},
		{"web/app/settings/page.tsx", "/settings", "", "export default Settings", true},
		{"web/routes.ts", "/account/settings", "", "children: [{path: 'settings'}]", true},
		{"web/routes.ts", "/account/profile", "", "children: [{path: 'settings'}]", false},
		{"web/routes.ts", "/account/settings", "", "title: 'settings'", false},
		{"web/routes.ts", "/account/settings", "", "path: '/settings'", false},
		{"web/routes.ts", "/p/123/x", "", "href = `/p/${id}/x`", true},
		{"web/routes.ts", "/p/123/y", "", "href = `/p/${id}/x`", false},
		{"web/app/(group)/x/page.tsx", "/x", "", "export default X", true},
		{"web/routes/settings._index.tsx", "/settings", "", "export default Settings", true},
		{"web/routes/teams.$id.settings.tsx", "/teams/7/settings", "", "export default Settings", true},
		{"web/app/docs/[...slug]/page.tsx", "/docs/a/b", "", "export default Page", true},
		{"web/app/docs/[...slug]/page.tsx", "/docs", "", "export default Page", false},
		{"web/app/docs/[[...slug]]/page.tsx", "/docs", "", "export default Page", true},
		{"web/app/docs/[[...slug]]/page.tsx", "/other/a", "", "export default Page", false},
		{"web/pages/index.tsx", "/", "", "export default App", true},
	} {
		if uiSourceMatches(&link.UiItem{SourcePath: tc.file, Route: tc.route, Name: tc.name}, []byte(tc.data)) != tc.want {
			t.Error(tc)
		}
	}
}
