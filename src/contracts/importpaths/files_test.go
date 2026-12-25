package importpaths

import "testing"

func TestFile(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"src/detail/Detail.jsx": "src/detail/Detail.jsx", "./src/detail/Detail.jsx": "src/detail/Detail.jsx",
		"src/./detail//Detail.jsx": "src/detail/Detail.jsx", "././a.go": "a.go", "src/detail/": "src/detail",
		"app/[id]/page two.tsx": "app/[id]/page two.tsx", "..name/a.go": "..name/a.go",
		"": "", ".": "", "./": "", "/src/a.go": "", "../a.go": "", "src/../a.go": "", "src/..": "", `src\a.go`: "",
		`.\src/a.go`: "", "C:/src/a.go": "", " src/a.go": "", "src/a.go ": "", "src/\x00": "",
	} {
		if got, ok := File(name); got != want || ok != (want != "") {
			t.Errorf("%q is %q (%v), want %q.", name, got, ok, want)
		}
	}
}
