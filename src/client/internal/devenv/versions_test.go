package devenv

import "testing"

func TestEngineRanges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		expr, match, miss string
	}{
		{"20", "20.19.3", "21.0.0"},
		{"20.19.x", "20.19.10", "20.20.0"},
		{"^20.19.0 || >=22.12.0", "20.19.3", "21.0.0"},
		{"^20.19.0 || >=22.12.0", "23.0.0", "22.11.0"},
		{">= 18.10 < 20", "18.10.0", "18.9.0"},
		{">20.1 <=20.3", "20.3.9", "20.1.1"},
		{">20.1.0 <=20.3.9", "20.1.1", "20.3.10"},
		{"~22.12", "22.12.1", "22.13.0"},
		{"^0.10.0", "0.10.9", "0.11.0"},
		{"^0.0.5", "0.0.5", "0.0.6"},
		{"18.19 - 20.3", "20.3.9", "18.18.9"},
		{"=v26.13.0", "26.13.0", "26.13.1"},
		{"*", "24.14.0", "24.14.0-beta"},
	} {
		var r requirement
		if err := r.add("engines.node", tc.expr); err != nil || !r.matches(tc.match) || r.matches(tc.miss) {
			t.Errorf("unexpected result for %+v, %v", tc, err)
		}
	}
	for _, expr := range []string{"", "||", "22 ||", ">=20 <20", "v", "latest", "20.x.3", "9999999999999", ">=20; exit 1"} {
		var r requirement
		if err := r.add("engines.node", expr); err == nil {
			t.Errorf("accepted unsupported or empty range %q", expr)
		}
	}
}

func TestNormalizedVersion(t *testing.T) {
	t.Parallel()
	if !validVersion("1.26.11") {
		t.Error("rejected stable version")
	}
	for _, bad := range []string{"", "v1.26.11", "go1.26.11", "1.2", "1.2.*", "1.2.3.4", "01.2.3", "1.2.3\n", "1.2.3-beta", "+1.2.3", "1..3"} {
		if validVersion(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
}
