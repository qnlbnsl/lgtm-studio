package acceptance

import (
	"regexp"
	"strings"
)

// MethodGuide tells a reviewer how to name what backs a result. Every part of it is optional.
const MethodGuide = "When a Studio test run backs a result, start its evidence with [test run=<run identifier> result=passed], or result=failed. Start it with [preview] or [picture] for what you saw there. Plain text is a reading. Studio compares a named run with its records."

// A Claim is what a reviewer states about how it observed a check.
type Claim struct {
	// Method is reading, test, preview or picture.
	Method string
	// Run and Result are the named test run and its stated result, passed or failed. Both can be empty.
	Run, Result string
	// Text is the observation without the statement in front of it. It is empty when nothing follows.
	Text string
}

// A Markdown link such as [test](test.go) and a repeated tag such as [suite:go] belong to the text.
var methodPrefix = regexp.MustCompile(`^\[(reading|test|preview|picture)((?:[\s,][^\[\]]*)?)\](?:[^(]|$)`)

// ReadClaim never fails. A part that it does not know is left out, because a slip in the form must
// not cost a review. Vague refuses a statement that has neither an observation nor a run.
func ReadClaim(evidence string) Claim {
	match := methodPrefix.FindStringSubmatch(evidence)
	if match == nil {
		return Claim{Method: "reading", Text: evidence}
	}
	claim := Claim{Method: match[1], Text: strings.TrimSpace(evidence[len("[]")+len(match[1])+len(match[2]):])}
	if claim.Method != "test" {
		return claim
	}
	given := map[string]bool{}
	for _, field := range strings.FieldsFunc(match[2], func(r rune) bool { return r == ' ' || r == '\t' || r == ',' }) {
		key, value, _ := strings.Cut(field, "=")
		if given[key] && (key == "run" || key == "result") {
			// Two values of one field state nothing, so the evidence is plain text.
			claim.Run, claim.Result = "", ""
			if len(claim.Text) >= minResultBytes {
				claim.Method, claim.Text = "reading", evidence
			}
			return claim
		}
		given[key] = true
		switch {
		case key == "run":
			claim.Run = value
		case key == "result" && (value == "passed" || value == "failed"):
			claim.Result = value
		}
	}
	return claim
}
