package importscope

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
)

// maxFindings bounds what one approval names.
const maxFindings = 16

// Requirement is one statement of the final draft of an import.
type Requirement struct {
	Number    int
	Text      string
	Exclusion bool
	// Pending is a proposal that the owner has not decided.
	Pending bool
}

// approval is what the saved Extras of an import approve.
type approval struct {
	extras    *web.ImportExtras
	inventory *web.RepositoryInventory
	// policy is the owner's permission to run the applications: prepare, manual, skip, or empty.
	policy string
	// unchosen are the test suites of the definition that the owner did not choose.
	unchosen []string
	// seeded counts the statements with which Studio started the draft. They describe the guide.
	seeded int
}

// Outside returns what the saved Extras of an import do not approve in its confirmed requirements, one
// sentence for each finding. The owner approves the requirements with Extras when it returns nothing.
// It judges the text that the owner reads, never a claim of the lead, and it grants nothing: the start
// of a preview, an installation and a test run each check the owner's permission again.
func Outside(ctx context.Context, q rowReader, project string, requirements []Requirement) ([]string, error) {
	var a approval
	var raw, inventory, head, deliverables, definition string
	err := q.QueryRow(ctx, `SELECT p.import_extras,p.import_extras_inventory,coalesce(p.import_start_commit,''),p.import_deliverables,
 coalesce((SELECT o.setup_policy FROM import_options o WHERE o.project_id=p.id),''),
 coalesce((SELECT o.test_definition FROM import_options o WHERE o.project_id=p.id),'')
 FROM projects p WHERE p.id=$1`, project).
		Scan(&raw, &inventory, &head, &deliverables, &a.policy, &definition)
	if errors.Is(err, pgx.ErrNoRows) {
		return []string{"The import was not found."}, nil
	}
	if err != nil {
		return nil, err
	}
	if a.extras, err = DecodeExtras(raw); err != nil {
		return nil, err
	}
	if a.extras == nil {
		return []string{"The owner has not saved Extras."}, nil
	}
	a.inventory = PinnedInventory(inventory, head)
	var seeded []string
	if err := json.Unmarshal([]byte(deliverables), &seeded); err != nil {
		return nil, err
	}
	a.seeded = len(seeded)
	if definition != "" {
		var suites struct {
			Suites []struct {
				Key string `json:"key"`
			} `json:"suites"`
		}
		if err := json.Unmarshal([]byte(definition), &suites); err != nil {
			return []string{"Studio cannot read the test definition of this import."}, nil
		}
		for _, suite := range suites.Suites {
			if !slices.Contains(a.extras.Suites, suite.Key) {
				a.unchosen = append(a.unchosen, suite.Key)
			}
		}
	}
	return a.outside(requirements), nil
}

var (
	// target is a verification target at the start of a check, such as [screens:12].
	target = regexp.MustCompile(`(?m)^\s*(?:-\s+)?\[(?:design|design-edit|screens?|components|state):[^\]\n]*\]`)
	tag    = regexp.MustCompile(`\[[a-z-]+:[^\]\n]*\]`)
	quoted = regexp.MustCompile("`([^`\n]+)`")
	// slashed is a path outside backticks. A single word counts as a path only in backticks.
	slashed = regexp.MustCompile(`[\w@.\-\[\]()]+(?:/[\w@.\-\[\]()]+)+`)
	tests   = regexp.MustCompile(`(?i)\b(?:tests?|suites?)\b`)
	runs    = regexp.MustCompile(`(?i)\b(?:runs?|execut(?:e|es)|reruns?)\b`)

	// An instruction opens a sentence or a check. A description such as "the guide lists the install
	// command" is none.
	opening = `(?im)(?:^|[.;:]\s)\s*(?:[-*]\s+|\d+\.\s+)?(?:(?:then|also|first|next)\s+)?`
	install = regexp.MustCompile(opening + `(?:install|download)\b` +
		`|(?i)\b(?:studio|agents?|teams?|the (?:lead|team|import|agents?))\s+(?:(?:then|first|also|may|can|will)\s+)?(?:installs?|downloads?)\b` +
		`|(?i)\b(?:run|runs|execute|executes)\b[^.\n]*\b(?:npm (?:ci|i|install)|pnpm (?:i|install|add)|yarn(?: install| add)?|bun (?:i|install|add)|pip3? install|go install)\b`)
	host = regexp.MustCompile(`(?i)\b(?:run|runs|execute|executes|with|install|installs)\b[^.\n]*\b(?:brew|apt|apt-get|dnf|pacman|(?:npm|pnpm)\s[^.\n]*(?:-g|--global))\b`)
	work = regexp.MustCompile(opening + `(?:refactor|rewrite|fix|repair|upgrade|migrate|delete|remove|replace|publish|push|merge|deploy|release|implement|redesign)\b`)
)

func (a approval) outside(requirements []Requirement) []string {
	var found []string
	add := func(format string, args ...any) {
		if sentence := fmt.Sprintf(format, args...); len(found) < maxFindings && !slices.Contains(found, sentence) {
			found = append(found, sentence)
		}
	}
	const ui, suite = web.ImportPart_IMPORT_PART_INTERFACE, web.ImportPart_IMPORT_PART_TESTS
	screens := NowPaths(a.extras, ui)
	permitted := a.policy == "prepare" || a.policy == "manual"
	delivered := map[string]bool{}
	for _, r := range requirements {
		if r.Pending {
			add("Statement %d is a proposal.", r.Number)
			continue
		}
		visual := target.MatchString(r.Text)
		paths := namedPaths(r.Text)
		if r.Exclusion {
			// An exclusion may not take back a part that the owner imports now.
			for _, name := range paths {
				for _, part := range []web.ImportPart{ui, suite} {
					if cell := a.cell(name, part); cell != nil && cell.Timing == web.ImportExtraChoice_TIMING_NOW && (part == suite || permitted) {
						add("Statement %d excludes work on %s, which Extras import now.", r.Number, cell.Component)
					}
				}
			}
			if visual && permitted && len(screens) > 0 {
				add("Statement %d excludes a part of the user interface, which Extras import now.", r.Number)
			}
			continue
		}
		if host.MatchString(r.Text) {
			add("Statement %d installs a tool on the machine.", r.Number)
		} else if a.policy != "prepare" && install.MatchString(r.Text) {
			add("Statement %d installs packages, which the owner has not permitted.", r.Number)
		}
		if work.MatchString(r.Text) {
			add("Statement %d asks for work that is no part of an import.", r.Number)
		}
		guide := !visual && r.Number > 0 && r.Number <= a.seeded
		for _, key := range a.unchosen {
			if runsSuite(r.Text, key, guide) {
				add("Statement %d uses the test suite %s, which the owner did not choose.", r.Number, key)
			}
		}
		if a.inventory == nil && (visual || !guide && tests.MatchString(r.Text)) {
			add("Studio cannot check statement %d without the scan of the starting commit.", r.Number)
			continue
		}
		switch {
		case visual:
			if len(screens) > 0 && !permitted {
				add("Statement %d needs the running application, which the owner has not permitted.", r.Number)
			}
			var names bool
			for _, name := range paths {
				cell := a.cell(name, ui)
				switch {
				case cell != nil && cell.Timing == web.ImportExtraChoice_TIMING_NOW:
					names, delivered[cell.Component] = true, true
				case cell != nil:
					add("Statement %d includes the user interface of %s, which Extras do not import now.", r.Number, cell.Component)
				default:
					if group := a.measured(name, ui); group != "" {
						add("Statement %d includes the user interface of %s, which Extras do not hold.", r.Number, group)
					}
				}
			}
			if !names {
				add("Statement %d names no user interface that Extras import now.", r.Number)
			}
		case guide:
			// Studio started the draft with this statement, and every import writes the guide.
		case tests.MatchString(r.Text):
			var names bool
			for _, name := range paths {
				cell := a.cell(name, suite)
				switch {
				case cell != nil && cell.Timing == web.ImportExtraChoice_TIMING_NOW:
					names = true
				case cell != nil:
					add("Statement %d includes the tests of %s, which Extras do not import now.", r.Number, cell.Component)
				default:
					if group := a.measured(name, suite); group != "" {
						add("Statement %d includes the tests of %s, which Extras do not hold.", r.Number, group)
					}
				}
			}
			if !names {
				add("Statement %d names no tests that Extras import now.", r.Number)
			}
		default:
			add("Statement %d names no part of the import.", r.Number)
		}
	}
	if permitted {
		for _, name := range screens {
			if !delivered[name] {
				add("No statement delivers the user interface of %s.", name)
			}
		}
	}
	return found
}

// runsSuite reports a use of a test suite. The guide may name every suite, but it runs none.
func runsSuite(text, key string, guide bool) bool {
	named := "`" + key + "`"
	if !guide {
		return strings.Contains(text, named)
	}
	for _, sentence := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == ';' }) {
		if strings.Contains(sentence, named) && runs.MatchString(strings.ReplaceAll(sentence, named, "")) {
			return true
		}
	}
	return false
}

// namedPaths returns the repository paths that a statement names. A path stands in backticks or holds a slash.
func namedPaths(text string) []string {
	text = tag.ReplaceAllString(text, " ")
	var names []string
	add := func(name string) {
		name = strings.TrimPrefix(strings.TrimRight(strings.TrimSpace(name), "/.,"), "./")
		if clean, ok := importpaths.File(name); ok && !slices.Contains(names, clean) {
			names = append(names, clean)
		}
	}
	for _, match := range quoted.FindAllStringSubmatch(text, -1) {
		add(match[1])
	}
	for _, match := range slashed.FindAllString(quoted.ReplaceAllString(text, " "), -1) {
		add(match)
	}
	return names
}

func holds(component, name string) bool {
	return component == name || component != "Root" && strings.HasPrefix(name, component+"/")
}

// cell returns the closest cell of Extras that holds a path. A cell of a nested folder precedes its parent.
func (a approval) cell(name string, part web.ImportPart) *web.ImportExtraChoice {
	var closest *web.ImportExtraChoice
	for _, c := range a.extras.GetCells() {
		if c.Part == part && holds(c.Component, name) && (closest == nil || len(c.Component) > len(closest.Component)) {
			closest = c
		}
	}
	return closest
}

// measured returns the scanned folder with screens or tests that holds a path outside every cell.
func (a approval) measured(name string, part web.ImportPart) string {
	var closest string
	consider := func(folder string, tests, screens uint32, components bool) {
		has := tests > 0
		if part == web.ImportPart_IMPORT_PART_INTERFACE {
			has = screens > 0 || components
		}
		if has && holds(folder, name) && len(folder) > len(closest) {
			closest = folder
		}
	}
	for _, c := range a.inventory.GetComponents() {
		consider(c.Name, c.Tests, c.Screens, c.HasInterfaceComponents)
		for _, sub := range c.Subpaths {
			consider(sub.Name, sub.Tests, sub.Screens, sub.HasInterfaceComponents)
		}
	}
	return closest
}
