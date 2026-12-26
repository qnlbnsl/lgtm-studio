package graph

import (
	"fmt"
	"strings"
	"unicode"
)

// The wording of the descriptions over the whole map. A sentence that repeats word for word is
// easy to find. A fill-in-the-blank sentence is not: a generator puts another name into the same
// text for every item, so no two sentences are equal and none of them says anything.
//
// The check compares shapes. It takes the words out of a text that belong to its own item, which
// are the words of its path, its address and its definitions, with their numbers. What stays is
// the shape. Any other number stays too and weighs as two words, because a limit or a period says
// something of its own. Then the check looks at each run of four words of the shape and counts the
// items whose descriptions hold the same run. A description in which most words lie in runs that
// many items hold is filler, whatever its phrases are. The check holds no list of phrases.
//
// Similar files may have similar descriptions. A run counts only when at least wordingOthers other
// items hold it, so several migrations or several watches read alike without a refusal, and what a
// description says of its own weighs against the runs that it shares. A run with fewer than two
// words that carry a meaning, such as "of the", never counts. A name is short, so distinct
// explanations can carry alike names. A common name therefore refuses nothing: the agent is asked
// for a better one, and a run of a name needs nameOthers.
//
// The limits were measured on 2026-12-26 on a real map of 2,768 descriptions, of which about 84
// percent were generated, and on the 870 leading comments of the same product code.

const (
	// wordingRun is the number of words of one run of a sentence, and nameRun of a name.
	wordingRun, nameRun = 4, 2
	// wordingPercent is the share of a text's own words that may lie in common runs.
	wordingPercent = 60
	// wordingOthers and nameOthers are how many other items must hold a run to make it common.
	wordingOthers, nameOthers = 6, 12
)

// functionWords carry no meaning of their own, so they neither make a run count nor are counted.
var functionWords = map[string]bool{}

func init() {
	for _, word := range strings.Fields(`a an the and or of to in for on with by from as at is are was were be been has have had
		it its this that these those which who whose what when where while if then than so not no into onto over under between
		through during before after about their them they each every all any one`) {
		functionWords[word] = true
	}
}

// Wording holds the shapes of the descriptions of a map.
type Wording struct {
	// runs counts the items that hold each run, and texts keeps the description of each item.
	runs  map[string]int
	texts map[string]wordedText
}

type wordedText struct {
	runs                     map[string]bool
	name, summary, technical []string
}

// NewWording returns the wording of a map without descriptions.
func NewWording() *Wording {
	return &Wording{runs: map[string]int{}, texts: map[string]wordedText{}}
}

// Put records the description of an item in place of the one it had.
func (w *Wording) Put(t DescriptionTarget, label, summary, technical string) {
	w.Drop(t.Item)
	names := map[string]bool{}
	for name := range t.names {
		names[stem(name)] = true
		for _, number := range strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsDigit(r) }) {
			names[number], names[strings.TrimLeft(number, "0")] = true, true
		}
	}
	text := wordedText{runs: map[string]bool{}, name: shape(label, names), summary: shape(summary, names), technical: shape(technical, names)}
	for _, part := range [][]string{text.summary, text.technical} {
		eachRun(part, wordingRun, func(_ int, run string) { text.runs[run] = true })
	}
	eachRun(text.name, nameRun, func(_ int, run string) { text.runs["name "+run] = true })
	for run := range text.runs {
		w.runs[run]++
	}
	w.texts[t.Item] = text
}

// Drop forgets the description of an item.
func (w *Wording) Drop(item string) {
	for run := range w.texts[item].runs {
		w.runs[run]--
	}
	delete(w.texts, item)
}

// Refuse says why the recorded description of an item is filler, or returns "".
func (w *Wording) Refuse(item string) string {
	text, ok := w.texts[item]
	if !ok {
		return ""
	}
	const instead = " Read the source with architecture_read_source and say what only this item does. " +
		"When you cannot tell, send the item again without a name and a sentence, and the map shows the comment of the code."
	for _, part := range []struct {
		what  string
		words []string
	}{{"sentence", text.summary}, {"technical sentence", text.technical}} {
		if common := w.common(part.words, wordingRun, wordingOthers, ""); common != "" {
			return fmt.Sprintf("The %s is a fill-in text: at least %d other items carry %q with other names in it.%s", part.what, wordingOthers, common, instead)
		}
	}
	return ""
}

// CommonName returns the words that the name of an item shares with the names of many others, or "".
func (w *Wording) CommonName(item string) string {
	return w.common(w.texts[item].name, nameRun, nameOthers, "name ")
}

// RefusedAgain reports whether a text repeats the part for which a saved description was refused.
func (d Description) RefusedAgain(summary, technical string) bool {
	if strings.HasPrefix(d.Refused, "The technical") {
		return d.Technical == technical
	}
	return d.Refused != "" && d.Summary == summary
}

// common returns the longest stretch of a shape that lies in common runs when most of its words
// do, or "".
func (w *Wording) common(words []string, size, others int, prefix string) string {
	covered := make([]bool, len(words))
	eachRun(words, size, func(at int, run string) {
		// The item itself holds the run once.
		if w.runs[prefix+run]-1 >= others {
			for i := at; i < min(at+size, len(words)); i++ {
				covered[i] = true
			}
		}
	})
	counted, own := 0, 0
	best, from := []string(nil), 0
	for i, word := range words {
		if !covered[i] {
			from = i + 1
		} else if i+1-from > len(best) {
			best = words[from : i+1]
		}
		if !meaningful(word) {
			continue
		}
		weight := 1
		if isNumber(word) {
			weight = 2
		}
		own += weight
		if covered[i] {
			counted += weight
		}
	}
	if own == 0 || counted*100 < wordingPercent*own {
		return ""
	}
	return strings.ReplaceAll(strings.Join(best, " "), blank, "…")
}

// blank stands in a shape for the words that belong to the item.
const blank = "_"

// meaningful reports whether a word of a shape says something. A single letter is the rest of a
// word such as "owner's", and a single digit is a number.
func meaningful(word string) bool {
	return !functionWords[word] && (len(word) > 1 || isNumber(word))
}

func isNumber(word string) bool { return word[0] >= '0' && word[0] <= '9' }

// shape returns the words of a text with a blank for each stretch of the item's own words.
func shape(text string, names map[string]bool) []string {
	var out []string
	for _, word := range words(text) {
		if names[stem(word)] {
			word = blank
		}
		if word == blank && len(out) > 0 && out[len(out)-1] == blank {
			continue
		}
		out = append(out, word)
	}
	return out
}

// eachRun calls visit with every run of a shape that holds at least two words with a meaning. A
// shape that is shorter than one run is a run of its own.
func eachRun(words []string, size int, visit func(at int, run string)) {
	for at := 0; at < max(len(words)-size+1, min(len(words), 1)); at++ {
		run := words[at:min(at+size, len(words))]
		meaning := map[string]bool{}
		for _, word := range run {
			if meaningful(word) {
				meaning[word] = true
			}
		}
		if len(meaning) >= 2 {
			visit(at, strings.Join(run, " "))
		}
	}
}

// stem takes the common endings off a word, so that "agents" counts as the item's word "agent".
func stem(word string) string {
	for _, ending := range [][2]string{{"ies", "y"}, {"ing", ""}, {"ed", ""}, {"es", ""}, {"s", ""}} {
		if base, ok := strings.CutSuffix(word, ending[0]); ok && len(base) >= 3 {
			return base + ending[1]
		}
	}
	return word
}
