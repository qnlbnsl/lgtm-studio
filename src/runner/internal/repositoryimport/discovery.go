package repositoryimport

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/previewpackages"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/testrun"
	"google.golang.org/protobuf/proto"
)

const testsPath = ".lgtm/tests.json"

// Discover derives data, never executable instructions, from the checked
// revision. The installed runner independently verifies approval at dispatch.
func Discover(inv *web.RepositoryInventory, selection *web.ImportExtras, tools []testrun.Tool) *web.ImportDiscovery {
	d := &web.ImportDiscovery{Questions: slices.Clone(inv.GetDiscovery().GetQuestions())}
	facts := map[[4]string]bool{}
	add := func(component, kind, value, source string) {
		if source != "" {
			facts[[4]string{component, kind, value, source}] = true
		}
	}
	for _, c := range inv.Components {
		samples := slices.Clone(c.Examples)
		slices.Sort(samples)
		if len(samples) > 0 {
			add(c.Name, "product", fmt.Sprintf("%d files", c.Files), samples[0])
		}
		for _, name := range c.PackageManifests {
			add(c.Name, "manifest", path.Base(name), name)
		}
		for _, name := range c.WorkspaceLockfiles {
			add(c.Name, "lockfile", path.Base(name), name)
		}
	}
	for _, f := range inv.GetDiscovery().GetFacts() {
		add(f.Component, f.Kind, f.Value, f.Source)
	}
	for _, name := range inv.TestMarkers {
		switch name {
		case "playwright", "go-darwin":
			continue // These are marker names, not paths.
		}
		kind := "manifest"
		if slices.Contains(previewpackages.NodeLocks, name) || name == "uv.lock" {
			kind = "lockfile"
		}
		add("Root", kind, name, name)
	}
	if inv.Partial {
		d.Questions = append(d.Questions, "The committed source scan was incomplete. Confirm the omitted paths.")
	}
	// Resolve a shared workspace once. Conflicting managers in a directory
	// produce one question, independently of how many products use them.
	managers := map[string]map[string]bool{}
	for fact := range facts {
		component, kind, name, file := fact[0], fact[1], fact[2], fact[3]
		switch kind {
		case "lockfile":
			if slices.Contains(previewpackages.NodeLocks, path.Base(file)) {
				dir := path.Dir(file)
				if managers[dir] == nil {
					managers[dir] = map[string]bool{}
				}
				managers[dir][file] = true
			}
		case "unreadable":
			d.Questions = append(d.Questions, "Confirm the package settings in "+file+".")
		case "manifest":
			if name == "go.mod" {
				add(component, "install", "go mod download", file)
			}
		}
	}
	// The actual lockfile path is the evidence. Never execute a package script
	// from this scan or forward arbitrary manifest contents to an agent.
	if len(inv.GetDiscovery().GetQuestions()) == 0 {
		for dir, locks := range managers {
			if len(locks) > 1 {
				d.Questions = append(d.Questions, "Choose the package manager for "+dir+" because several lockfiles are present.")
				continue
			}
			for file := range locks {
				command := map[string]string{"pnpm-lock.yaml": "pnpm install --frozen-lockfile", "package-lock.json": "npm ci", "yarn.lock": "yarn install --frozen-lockfile", "bun.lock": "bun install --frozen-lockfile", "bun.lockb": "bun install --frozen-lockfile"}[path.Base(file)]
				for f := range facts {
					if f[1] == "lockfile" && f[3] == file {
						add(f[0], "install", command, file)
					}
				}
			}
		}
	}
	if inv.TestDefinition != nil {
		tests, err := testrun.ImportTests(*inv.TestDefinition, selection)
		if err != nil {
			d.Questions = append(d.Questions, "Check the committed test settings in "+testsPath+".")
		} else {
			d.TestDefinitionSha256 = tests.Digest
			var components []string
			for _, c := range inv.Components {
				if c.TestsPartial || c.Tests > 0 {
					components = append(components, c.Name)
				}
				for _, sub := range c.Subpaths {
					if sub.TestsPartial || sub.Tests > 0 {
						components = append(components, sub.Name)
					}
				}
			}
			d.SuiteScopes = tests.Scopes(components)
			for _, key := range tests.Defined {
				add("Root", "suite", key, testsPath)
			}
			if selection.GetTestDefinitionSha256() != "" && !tests.Approved {
				d.Questions = append(d.Questions, "Confirm the changed test definition or selected suites before running tests.")
			} else {
				d.Suites = tests.Suites
				d.MissingTools = tests.Missing(tools)
			}
		}
	} else if slices.Contains(inv.Settings, testsPath) {
		d.Questions = append(d.Questions, "The committed test settings could not be read.")
	}
	keys := slices.SortedFunc(maps.Keys(facts), func(a, b [4]string) int {
		for i := range a {
			if order := cmp.Compare(a[i], b[i]); order != 0 {
				return order
			}
		}
		return 0
	})
	for _, k := range keys {
		d.Facts = append(d.Facts, &web.ImportFact{Component: k[0], Kind: k[1], Value: k[2], Source: k[3]})
	}
	slices.Sort(d.Questions)
	d.Questions = slices.Compact(d.Questions)
	d.Guide = guide(inv, d)
	return d
}

func guide(inv *web.RepositoryInventory, d *web.ImportDiscovery) string {
	// A committed, verified guide is an existing deliverable. Do not overwrite
	// it with a shorter generated one, or duplicate it in the same reply.
	if inv.RepositoryGuide != "" {
		return ""
	}
	safe := strings.NewReplacer("\n", " ", "\r", " ", string(rune(96)), "'", "<", "&lt;", ">", "&gt;")
	var text strings.Builder
	fmt.Fprintf(&text, "# Repository guide\n\nThese facts come from commit %s.\n", inv.Head)
	for _, f := range d.Facts {
		var line string
		switch f.Kind {
		case "product":
			line = fmt.Sprintf("The %s group contains %s. One source file is %s.", f.Component, f.Value, f.Source)
		case "entry":
			line = "An interface entry point is " + f.Source + "."
		case "interface":
			line = "An interface component is defined in " + f.Source + "."
		case "test":
			line = "Tests are declared in " + f.Source + "."
		case "install":
			line = "The dependency command for " + f.Source + " is " + f.Value + "."
		case "script":
			line = "The " + f.Value + " script is declared in " + f.Source + "."
		case "suite":
			line = "The " + f.Value + " test suite is defined in " + f.Source + "."
		default:
			continue
		}
		text.WriteString("\n- " + safe.Replace(line))
	}
	if len(d.Questions) > 0 {
		text.WriteString("\n\n## Open questions\n")
		for _, q := range d.Questions {
			text.WriteString("\n- " + safe.Replace(q))
		}
	}
	return text.String() + "\n"
}

// FitDiscovery preserves suite approvals and the original component list.
// Never truncate a file name, sentence, or a command to fit the reply.
func FitDiscovery(d *web.ImportDiscovery, limit int) {
	if d == nil || proto.Size(d) <= limit {
		return
	}
	d.Guide = ""
	// A generated guide is redundant when all of its facts still fit.
	if proto.Size(d) <= limit {
		return
	}
	d.WaitForScope = false
	const omitted = "The discovery reply could not include every source fact. Narrow the selected scope."
	if !slices.Contains(d.Questions, omitted) {
		d.Questions = append([]string{omitted}, d.Questions...)
	}
	for _, assignment := range d.Assignments {
		if assignment.Part == "architecture" {
			continue
		}
		assignment.SingleProduct = false
		assignment.State = "pending"
		assignment.Detail = "Check the omitted " + assignment.Part + " evidence."
	}
	facts := d.Facts
	d.Facts = nil
	// Retain complete questions only. Compute a byte budget once even
	// when the checkout has thousands of manifests.
	questions := d.Questions[1:]
	d.Questions = d.Questions[:1]
	// Never return a partial proof of suite ownership.
	if proto.Size(d) > limit {
		d.SuiteScopes = nil
	}
	budget := limit - proto.Size(d)
	for _, question := range questions {
		size := len(question) + 5
		if size > budget {
			break
		}
		d.Questions = append(d.Questions, question)
		budget -= size
	}
	for _, f := range facts {
		budget -= proto.Size(f) + 4
		if budget < 0 {
			break
		}
		d.Facts = append(d.Facts, f)
	}
}
