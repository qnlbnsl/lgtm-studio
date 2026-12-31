package importscope

import "testing"

func TestImportResourceChoice(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		"{}":                            "",
		`{"resourceUsage":"low"}`:       "low",
		`{"resource_usage":"balanced"}`: "balanced",
	} {
		choice, err := DecodeExtras(raw)
		if err != nil || choice == nil || choice.ResourceUsage != want {
			t.Errorf("Decoded %s as %v, want a confirmed choice with resource usage %q, error %v", raw, choice, want, err)
		}
	}
	if choice, err := DecodeExtras(""); err != nil || choice != nil {
		t.Errorf("An undecided import acquired a resource choice: %v, %v", choice, err)
	}
}
