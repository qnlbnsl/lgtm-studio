package devenv

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Only stable releases can be selected. A partial version such as 22.3
// supplies two components and has a lower bound of 22.3.0.
type release [3]int

// Leave room to increment a component for an exclusive upper bound, even
// when the client runs on a machine with 32-bit integers.
const componentDigits = 9

func parseRelease(s string) (v release, precision int, ok bool) {
	if len(s) > 3*componentDigits+2 {
		return v, 0, false
	}
	for i, part := range strings.Split(s, ".") {
		if i >= 3 {
			return v, 0, false
		}
		if part == "x" || part == "X" || part == "*" {
			continue
		}
		if precision != i || len(part) > componentDigits || (len(part) > 1 && part[0] == '0') {
			return v, 0, false
		}
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil {
			return v, 0, false
		}
		v[i] = int(n)
		precision++
	}
	return v, precision, true
}

func validVersion(s string) bool {
	_, n, ok := parseRelease(s)
	return ok && n == 3
}

func (v release) less(w release) bool { return slices.Compare(v[:], w[:]) < 0 }

// next returns the exclusive upper bound at the given precision.
func (v release) next(precision int) release {
	if precision == 0 {
		return release{1_000_000_000}
	}
	v[precision-1]++
	clear(v[precision:])
	return v
}

type interval struct{ low, high release }

func (a interval) intersect(b interval) interval {
	if a.low.less(b.low) {
		a.low = b.low
	}
	if b.high.less(a.high) {
		a.high = b.high
	}
	return a
}

// comparator translates an npm comparator into a half-open interval.
// For example, <=22.3 includes all of 22.3, while <22.3 excludes it.
func comparator(op, value string) (interval, bool) {
	v, n, ok := parseRelease(strings.TrimPrefix(value, "v"))
	if !ok {
		return interval{}, false
	}
	limit := release{}.next(0)
	switch op {
	case "", "=":
		return interval{v, v.next(n)}, true
	case ">=":
		return interval{v, limit}, true
	case "<":
		return interval{high: v}, true
	case ">":
		return interval{v.next(n), limit}, true
	case "<=":
		return interval{high: v.next(n)}, true
	case "~":
		return interval{v, v.next(min(n, 2))}, true
	case "^":
		// A caret permits changes after the first nonzero component.
		for i := range n {
			if v[i] != 0 {
				n = i + 1
				break
			}
		}
		return interval{v, v.next(n)}, true
	}
	return interval{}, false
}

func parseInterval(text string) (interval, bool) {
	terms := strings.Fields(text)
	if len(terms) == 3 && terms[1] == "-" {
		terms = []string{">=" + terms[0], "<=" + terms[2]}
	}
	result := interval{high: release{}.next(0)}
	for i := 0; i < len(terms); i++ {
		term := terms[i]
		value := strings.TrimLeft(term, "<>=~^")
		op := term[:len(term)-len(value)]
		if value == "" && i+1 < len(terms) {
			i++
			value = terms[i]
		}
		part, ok := comparator(op, value)
		if !ok {
			return interval{}, false
		}
		result = result.intersect(part)
	}
	return result, len(terms) != 0
}

type requirement struct {
	choices     []interval
	description string
	program     string
}

func (r requirement) required() bool { return len(r.choices) > 0 }
func (r requirement) String() string { return r.description }

func (r requirement) exact() string {
	if len(r.choices) != 1 {
		return ""
	}
	a := r.choices[0]
	if a.high != a.low.next(3) {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d", a.low[0], a.low[1], a.low[2])
}

func (r requirement) matches(version string) bool {
	v, n, ok := parseRelease(version)
	if !ok || n != 3 {
		return false
	}
	for _, choice := range r.choices {
		if !v.less(choice.low) && v.less(choice.high) {
			return true
		}
	}
	return !r.required()
}

// add combines the alternatives in one declaration with every earlier
// declaration. This distinguishes a checkout conflict from a missing tool.
func (r *requirement) add(source, expr string) error {
	if len(expr) > 256 {
		return fmt.Errorf("%s version constraint is too long", source)
	}
	var parts []interval
	for alternative := range strings.SplitSeq(expr, "||") {
		part, ok := parseInterval(alternative)
		if !ok {
			return fmt.Errorf("%s needs a supported numeric version or range", source)
		}
		parts = append(parts, part)
	}
	return r.addIntervals(source, expr, parts)
}

func (r *requirement) addIntervals(source, expr string, parts []interval) error {
	previous := r.choices
	if !r.required() {
		previous = []interval{{high: release{}.next(0)}}
	}
	var choices []interval
	for _, part := range parts {
		for _, earlier := range previous {
			if both := earlier.intersect(part); both.low.less(both.high) {
				choices = append(choices, both)
			}
		}
	}
	description := source + " " + strings.Join(strings.Fields(expr), " ")
	if r.required() {
		description = r.description + ", " + description
	}
	if len(choices) == 0 {
		return fmt.Errorf("conflicting version requirements (%s)", description)
	}
	r.choices, r.description = choices, description
	return nil
}
