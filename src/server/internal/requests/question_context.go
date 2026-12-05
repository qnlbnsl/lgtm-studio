package requests

import (
	"regexp"
	"strings"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

var questionParagraphBreak = regexp.MustCompile(`(?:\r?\n[\t ]*){2,}`)

// addQuestionContext lifts the question's labelled paragraphs into the website record.
// The stored question and the form's answer indexes are unchanged.
func addQuestionContext(question *webv1.Question) {
	var text, background, impact []string
	for _, paragraph := range questionParagraphBreak.Split(question.Text, -1) {
		label, body, found := strings.Cut(strings.TrimSpace(paragraph), ":")
		if found {
			body = strings.TrimSpace(body)
			switch strings.ToLower(label) {
			case "background":
				if body != "" {
					background = append(background, body)
				}
				continue
			case "impact":
				if body != "" {
					impact = append(impact, body)
				}
				continue
			}
		}
		text = append(text, paragraph)
	}
	if len(background) > 0 {
		question.Background = new(strings.Join(background, "\n\n"))
	}
	if len(impact) > 0 {
		question.Impact = new(strings.Join(impact, "\n\n"))
	}
	if question.Background != nil || question.Impact != nil {
		if prompt := strings.TrimSpace(strings.Join(text, "\n\n")); prompt != "" {
			question.Text = prompt
		}
	}
}
