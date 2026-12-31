package architecture

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/linkrevision"
	"google.golang.org/protobuf/proto"
)

func TestImportProbeFollowsComponentReferences(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	gitIn(t, root, "init", "-q")
	commit := func(contents string) string {
		writeFile(t, root, "ui.tsx", contents)
		gitIn(t, root, "add", "-A")
		gitIn(t, root, "commit", "-qm", "Component revision")
		return strings.TrimSpace(gitIn(t, root, "rev-parse", "HEAD"))
	}
	before := `function inner() {return <b>old</b>}
export function Composer() {return inner()}
function helper() {return <Composer/>}
export const Thread = () => <div>{helper()}</div>
export function Avatar() {return <i title="Composer"/>}
export function Other() {return 1}`
	base := commit(before)
	req := &link.ArchitectureProbe{ImportSince: base}
	for _, name := range []string{"Avatar", "Composer", "Thread"} {
		req.ImportComponents = append(req.ImportComponents, &link.ImportComponent{SourcePath: "ui.tsx", Name: name})
	}
	for _, edit := range []string{
		strings.Replace(before, "return inner()", "return <b />", 1),
		strings.Replace(before, "old", "new", 1),
	} {
		commit(edit)
		writeFile(t, root, "ui.tsx", "broken working tree")
		got, err := probe(t.Context(), root, "", req, nil)
		if err != nil || !slices.Equal(got.AnalyzedPaths, []string{"ui.tsx"}) ||
			len(got.UnchangedComponents) != 1 || got.UnchangedComponents[0].GetName() != "Avatar" ||
			len(got.ChangedComponents) != 2 || got.ChangedComponents[0].GetName() != "Composer" || got.ChangedComponents[1].GetName() != "Thread" {
			t.Fatalf("expected only Composer and its transitive consumer to change, got %v %v", got, err)
		}
	}
	for _, edit := range []string{
		before + "\nwindow.effect = true",
		strings.Replace(before, "return 1", "return 2", 1),
		before + "\nexport function broken(",
		strings.Replace(before, "export function Avatar", "function Avatar", 1),
	} {
		commit(edit)
		got, err := probe(t.Context(), root, "", req, nil)
		if err != nil || len(got.AnalyzedPaths) > 0 {
			t.Fatalf("unsupported change marked complete %v %v", got, err)
		}
	}
}

func TestAmbiguousModuleChangesRequireFullCheck(t *testing.T) {
	t.Parallel()
	requested := map[string]bool{"Composer": true, "Avatar": true}
	for name, src := range map[string]string{
		"module initializer": `const cached = Composer();`,
		"default export":     `export default function Other(){return Composer()}`,
		"alias":              `export {Composer as Other}`,
		"computed import":    `async function helper(p){return import(p)}`,
		"self import":        `import {Composer as Alias} from './ui'`,
		"dynamic reference":  `function helper(){return eval("Composer()")}`,
		"unrecorded export":  `export function Other(){return Composer()}`,
	} {
		before := src + "\n" + `export function Composer(){return 1}
export function Avatar(){return 3}`
		after := strings.Replace(before, "return 1", "return 2", 1)
		if got := moduleChanges("ui.tsx", []byte(before), []byte(after), requested, false); got != nil {
			t.Errorf("%s authorized reuse: %v", name, got)
		}
	}
}

func TestImportProbeRequiresIndependentModuleGraph(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	gitIn(t, root, "init", "-q")
	commit := func(value string) string {
		writeFile(t, root, "ui.tsx", `export function Composer(){return <b>`+value+`</b>}
export function Avatar(){return <i/>}`)
		gitIn(t, root, "add", "-A")
		gitIn(t, root, "commit", "-qm", "Component change")
		return strings.TrimSpace(gitIn(t, root, "rev-parse", "HEAD"))
	}
	for file, src := range map[string]string{
		"safe.tsx":              `import {Avatar as Icon} from "./ui"; export function Safe(){return <Icon/>}`,
		"used.tsx":              `import {Composer as Icon} from "./ui"; export function Used(){return <Icon/>}`,
		"routes/gallery.tsx":    `import {Safe} from "../safe.tsx"; export const Route=Safe`,
		"routes/other.tsx":      `import {Used} from "../used"; export const Route=Used`,
		"routes/alias.tsx":      `import {Route} from "@alias/screen"; export {Route}`,
		"routes/star.tsx":       `import * as UI from "../ui"; export const Route=UI.Avatar`,
		"routes/collision.tsx":  `import {Route} from "./dual"; export {Route}`,
		"routes/dual.tsx":       `export function Route(){return 1}`,
		"routes/dual.js":        `export function Route(){return 1}`,
		"routes/escape.tsx":     `import {Route} from "../../foreign"; export {Route}`,
		"routes/cycle.tsx":      `import "./cycle"; export function Route(){return "x"}`,
		"routes/missing.tsx":    `import {Route} from "./missing-dep"; export {Route}`,
		"routes/standalone.tsx": `import {h} from "preact"; export const Route=()=>h("i",{})`,
	} {
		writeFile(t, root, file, src)
	}
	base := commit("old")
	commit("new")
	writeFile(t, root, "used.tsx", "export const Used=0")
	req := &link.ArchitectureProbe{
		ImportSince:             base,
		ImportComponents:        []*link.ImportComponent{{SourcePath: "ui.tsx", Name: "Avatar"}, {SourcePath: "ui.tsx", Name: "Composer"}},
		ImportDependencySources: []string{"safe.tsx", "used.tsx", "routes/gallery.tsx", "routes/other.tsx", "routes/alias.tsx", "routes/star.tsx", "routes/missing.tsx", "routes/standalone.tsx", "routes/collision.tsx", "routes/escape.tsx", "routes/cycle.tsx"},
	}
	got, err := probe(t.Context(), root, "", req, nil)
	if err != nil || !slices.Equal(got.IndependentSources, []string{"safe.tsx", "routes/gallery.tsx", "routes/standalone.tsx"}) {
		t.Fatalf("expected only safe imports, got %v %v", got, err)
	}
}

func TestImportProbeWithholdsMixedModuleChanges(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	gitIn(t, root, "init", "-q")
	commit := func(value string) string {
		writeFile(t, root, "shared.tsx", `export const Button=()=> <b>`+value+`</b>`)
		writeFile(t, root, "page.tsx", `import {Button} from "./shared"; export const Home=()=> <Button/>; export const Shop=()=> <p>`+value+`</p>`)
		gitIn(t, root, "add", "-A")
		gitIn(t, root, "commit", "-qm", "Edit page and shared helper")
		return strings.TrimSpace(gitIn(t, root, "rev-parse", "HEAD"))
	}
	base := commit("old")
	commit("new")
	req := &link.ArchitectureProbe{ImportSince: base, ImportComponents: []*link.ImportComponent{
		{Name: "Button", SourcePath: "shared.tsx"}, {Name: "Home", SourcePath: "page.tsx"}, {Name: "Shop", SourcePath: "page.tsx"},
	}}
	got, err := probe(t.Context(), root, "", req, nil)
	if err != nil || len(got.AnalyzedPaths) != 0 || len(got.UnchangedComponents) != 0 {
		t.Fatalf("mixed change authorized reuse: %v %v", got, err)
	}
}

func TestComponentComparisonRejectsSharedState(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		`export default class theme { static x = "light" } export function Composer(){theme.x = "old"}`,
		`export default function theme(){} export function Composer(){theme.x = "old"}`,
		`const noop=()=>{}, theme=()=>{}; export function Composer(){theme.x = "old"}`,
		`class theme { static x = "light" } export function Composer(){theme.x = "old"}`,
		`function theme(){} export function Composer(){theme.x = "old"}`,
		`const theme=()=>{}; export function Composer(){theme["x"] = "old"}`,
		`function theme(){} export function Composer(){set(theme, "old")}`,
		`let theme = "light"; export function Composer(){theme = "old"}`,
		`import {theme} from "./store"; export function Composer(){theme.x="old"}`,
		`import {theme,setTheme} from "./store"; export function Composer(){setTheme("old")}`,
		`const theme = {}; export function Composer(){theme.x = "old"}`,
		`const theme = []; export function Composer(){theme.push("old")}`,
		`const theme = []; export function Composer(){set(theme, "old")}`,
		`let theme = "light"; function setTheme(s){theme=s}; export function Composer(){setTheme("old")}`,
	} {
		before := src + "\n" + `export function Avatar(){return <i>{theme}</i>}`
		after := strings.Replace(before, "old", "new", 1)
		if got := moduleChanges("ui.tsx", []byte(before), []byte(after), map[string]bool{"Composer": true, "Avatar": true}, false); got != nil {
			t.Errorf("shared state was treated as independent: %v", got)
		}
	}
}

func TestImportProbeRejectsIndirectCycleAndUnresolvedImports(t *testing.T) {
	t.Parallel()
	for _, spec := range []string{"./toolbar", "@unknown/toolbar", "./missing"} {
		root := t.TempDir()
		gitIn(t, root, "init", "-q")
		writeFile(t, root, "toolbar.tsx", `import {Composer} from "./ui"; export function Toolbar(){return <Composer/>}`)
		commit := func(value string) string {
			writeFile(t, root, "ui.tsx", `import {Toolbar} from "`+spec+`"; export function Composer(){return "`+value+`"} export function Avatar(){return <Toolbar/>}`)
			gitIn(t, root, "add", "-A")
			gitIn(t, root, "commit", "-qm", "Edit the composer")
			return strings.TrimSpace(gitIn(t, root, "rev-parse", "HEAD"))
		}
		base := commit("old")
		commit("new")
		req := &link.ArchitectureProbe{ImportSince: base, ImportComponents: []*link.ImportComponent{
			{Name: "Composer", SourcePath: "ui.tsx"}, {Name: "Avatar", SourcePath: "ui.tsx"},
		}}
		got, err := probe(t.Context(), root, "", req, nil)
		if err != nil || len(got.AnalyzedPaths) != 0 {
			t.Errorf("unknown import graph via %s authorized reuse: %v %v", spec, got, err)
		}
	}
}

func TestIndependentRoutesRequireAllUpstreamImporters(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	gitIn(t, root, "init", "-q")
	writeFile(t, root, "app/layout.tsx", `import {Composer as Compose} from "../ui"; export const Layout=()=> <Compose/>`)
	writeFile(t, root, "app/login/page.tsx", `export const Login=()=> <button/>`)
	commit := func(value string) string {
		writeFile(t, root, "ui.tsx", `export function Composer(){return "`+value+`"} export function Avatar(){return <i/>}`)
		gitIn(t, root, "add", "-A")
		gitIn(t, root, "commit", "-qm", "Edit Composer")
		return strings.TrimSpace(gitIn(t, root, "rev-parse", "HEAD"))
	}
	base := commit("old")
	commit("new")
	req := &link.ArchitectureProbe{ImportSince: base, ImportComponents: []*link.ImportComponent{{Name: "Composer", SourcePath: "ui.tsx"}, {Name: "Avatar", SourcePath: "ui.tsx"}}, ImportDependencySources: []string{"app/login/page.tsx"}}
	got, err := probe(t.Context(), root, "", req, nil)
	if err != nil || len(got.IndependentSources) != 0 {
		t.Fatalf("unrecorded parent layout did not invalidate child route: %v %v", got, err)
	}
	req.ImportDependencySources = append(req.ImportDependencySources, "app/layout.tsx")
	got, err = probe(t.Context(), root, "", req, nil)
	if err != nil || len(got.IndependentSources) != 0 {
		t.Errorf("recorded parent layout did not invalidate child route: %v %v", got, err)
	}
	writeFile(t, root, "app/layout.tsx", `import {Shell} from "./shell"; export const Layout=()=> <Shell/>`)
	writeFile(t, root, "app/shell.tsx", `import {Composer as Compose} from "../ui"; export const Shell=()=> <Compose/>`)
	req.ImportSince = commit("original")
	commit("changed")
	req.ImportDependencySources = []string{"app/login/page.tsx", "app/shell.tsx"}
	got, err = probe(t.Context(), root, "", req, nil)
	if err != nil || len(got.IndependentSources) != 0 {
		t.Errorf("indirect layout did not invalidate child route: %v %v", got, err)
	}
}

func TestIndependentSourcesBudgetIsPerGraph(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	gitIn(t, root, "init", "-q")
	var sources []string
	for i := range 70 {
		file := "route" + strconv.Itoa(i) + ".tsx"
		writeFile(t, root, file, `export const Login=()=> <button/>`)
		sources = append(sources, file)
	}
	for i := range 65 {
		writeFile(t, root, "many"+strconv.Itoa(i)+".tsx", `import "./many`+strconv.Itoa(i+1)+`.tsx"`)
	}
	writeFile(t, root, "many65.tsx", `export const Extra=1`)
	writeFile(t, root, "button.css", ".button {}")
	commit := func(value string) string {
		writeFile(t, root, "ui.tsx", `import "./button.css"; export function Composer(){return "`+value+`"} export function Avatar(){return <i/>}`)
		gitIn(t, root, "add", "-A")
		gitIn(t, root, "commit", "-qm", "Edit Composer")
		return strings.TrimSpace(gitIn(t, root, "rev-parse", "HEAD"))
	}
	base := commit("old")
	commit("new")
	req := &link.ArchitectureProbe{ImportSince: base, ImportComponents: []*link.ImportComponent{{Name: "Composer", SourcePath: "ui.tsx"}, {Name: "Avatar", SourcePath: "ui.tsx"}}, ImportDependencySources: append([]string{"many0.tsx"}, sources...)}
	got, err := probe(t.Context(), root, "", req, nil)
	if err != nil || !slices.Equal(got.IndependentSources, sources) || len(got.UnchangedComponents) != 1 {
		t.Fatalf("got %d independent sources and %d unchanged components, expected 70 and 1, error %v", len(got.GetIndependentSources()), len(got.GetUnchangedComponents()), err)
	}
	writeFile(t, root, "button.css", ".button{padding:1px}")
	commit("newer")
	got, err = probe(t.Context(), root, "", req, nil)
	if err != nil || len(got.AnalyzedPaths) > 0 {
		t.Fatalf("changed stylesheet authorized reuse: %v %v", got, err)
	}

	// A short inventory can still exhaust the shared graph budget before
	// the last parent is parsed. It could wrap an already admitted route.
	roots := []string{"route0.tsx", "many0.tsx"}
	for _, prefix := range []string{"second", "third", "fourth"} {
		for i := range 65 {
			writeFile(t, root, prefix+strconv.Itoa(i)+".tsx", `import "./`+prefix+strconv.Itoa(i+1)+`.tsx"`)
		}
		writeFile(t, root, prefix+"65.tsx", `export const Extra=1`)
		roots = append(roots, prefix+"0.tsx")
	}
	writeFile(t, root, "main.tsx", `import {Composer} from "./ui"; import {Login} from "./route0"; export const Main=()=> <Composer><Login/></Composer>`)
	req.ImportSince = commit("before")
	head := commit("after")
	req.ImportDependencySources = append(roots, "main.tsx")
	// Call the graph directly so a slow machine cannot pass by timeout.
	if got := independentSources(t.Context(), root, req, head, map[string]map[string]bool{"ui.tsx": {"Composer": true}}, map[string]bool{"ui.tsx": true}, nil); len(got) != 0 {
		t.Fatalf("uninspected parent allowed route reuse: %v", got)
	}
}

func TestIndependentSourcesRejectImplicitWrappers(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		module, parent string
		files          map[string]string
	}{
		"directory shell": {"ui.tsx", "app/shell/index.tsx", map[string]string{
			"app/layout.tsx":      `import {Shell} from "./shell"; export const Layout=()=> <Shell/>`,
			"app/shell/index.tsx": `import {Composer} from "../../ui"; export const Shell=()=> <Composer/>`,
		}},
		"directory module": {"ui/index.tsx", "", map[string]string{
			"app/layout.tsx": `import * as kit from "../ui"; export const Layout=({tag})=> kit[tag]()`,
		}},
		"dynamic import": {"ui.tsx", "routes/dynamic.tsx", map[string]string{
			"routes/dynamic.tsx": `export async function Route(p:string){return import(p)}`,
		}},
		"reexport": {"ui.tsx", "routes/reexport.tsx", map[string]string{
			"routes/reexport.tsx": `export {Composer as Route} from "../ui";`,
		}},
		"two lazy imports": {"ui.tsx", "app/main.tsx", map[string]string{
			"app/main.tsx": `import {lazy} from "react"; const Frame=lazy(()=>import("../ui").then(m=>({default:m.Composer}))); const Login=lazy(()=>import("./login").then(m=>({default:m.Login}))); export const Main=()=> <Frame><Login/></Frame>`,
		}},
		"unsupported parent": {"ui.tsx", "app/container.vue", map[string]string{
			"app/container.vue": `<script>import {Composer} from "../ui"; import {Login} from "./login";</script>`,
		}},
		"unparsed parent": {"ui.tsx", "app/container.tsx", map[string]string{
			"app/container.tsx": `export const Main = (`,
		}},
		"recorded main": {"ui.tsx", "app/main.tsx", map[string]string{
			"app/main.tsx": `import {Composer} from "../ui"; import {Login} from "./login"; export const Main=()=> <Composer><Login/></Composer>`,
		}},
		"lazy child": {"ui.tsx", "app/container.tsx", map[string]string{
			"app/container.tsx": `import {Composer} from "../ui"; export const Main=async()=> <Composer>{await import("./login")}</Composer>`,
		}},
		"edited ancestor": {"ui.tsx", "", map[string]string{
			"ui.tsx": `import "./app/login";`,
		}},
		"indirect child": {"ui.tsx", "app/container.tsx", map[string]string{
			"app/container.tsx": `import {Composer} from "../ui"; import {Page} from "./page"; export const Main=()=> <Composer><Page/></Composer>`,
			"app/page.tsx":      `import {Login} from "./login"; export const Page=()=> <Login/>`,
		}},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			gitIn(t, root, "init", "-q")
			for file, data := range tc.files {
				writeFile(t, root, file, data)
			}
			writeFile(t, root, "app/login.tsx", `export const Login=()=> <button/>`)
			commit := func(value string) string {
				writeFile(t, root, tc.module, tc.files[tc.module]+`export function Composer(){return "`+value+`"} export function Avatar(){return <i/>}`)
				gitIn(t, root, "add", "-A")
				gitIn(t, root, "commit", "-qm", "Change Composer")
				return strings.TrimSpace(gitIn(t, root, "rev-parse", "HEAD"))
			}
			base := commit("old")
			commit("new")
			req := &link.ArchitectureProbe{ImportSince: base, ImportComponents: []*link.ImportComponent{{Name: "Composer", SourcePath: tc.module}, {Name: "Avatar", SourcePath: tc.module}}, ImportDependencySources: []string{"app/login.tsx"}}
			if tc.parent != "" {
				req.ImportDependencySources = append(req.ImportDependencySources, tc.parent)
			}
			got, err := probe(t.Context(), root, "", req, nil)
			if err != nil || len(got.IndependentSources) != 0 {
				t.Errorf("wrapper authorized reuse of its child route: %v %v", got, err)
			}
		})
	}
}

func TestImportReplyFrameLimit(t *testing.T) {
	root := t.TempDir()
	gitIn(t, root, "init", "-q")
	writeFile(t, root, "ui.tsx", "export function Button(){return 1}")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-qm", "Start")
	req := &link.ArchitectureProbe{ImportSince: strings.TrimSpace(gitIn(t, root, "rev-parse", "HEAD")), ImportComponents: []*link.ImportComponent{{SourcePath: "ui.tsx", Name: "Button"}}}
	writeFile(t, root, "ui.tsx", "export function Button(){return 2}")
	for i := range 360 {
		writeFile(t, root, strings.Repeat("p", 190)+strconv.Itoa(i), "changed")
	}
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-qm", "Many paths")
	reply, err := probe(t.Context(), root, "", req, nil)
	if err != nil || !reply.GetImportCommitsTruncated() {
		t.Fatal("oversize history was not marked incomplete", err)
	}
	check := func() {
		answer := &link.ArchitectureCallReply{Result: &link.ArchitectureCallReply_Probe{Probe: reply}}
		call := &link.CallReply{CallId: strings.Repeat("a", 36), Result: &link.CallReply_Architecture{Architecture: answer}}
		if n := proto.Size(&link.ServeRequest{Up: &link.ServeRequest_Reply{Reply: call}}); n >= linkrevision.MessageBytes {
			t.Fatal("oversized service message", n)
		}
	}
	check()
	// A complete history can fit while its detailed comparison does not.
	reply.ImportCommitsTruncated = false
	reply.ImportCommits = []*link.ArchitectureScanCommit{{Paths: []string{"ui.tsx", strings.Repeat("x", probeReplyBytes-80)}}}
	probeComponents(t.Context(), root, req, reply)
	if len(reply.AnalyzedPaths)+len(reply.ChangedComponents)+len(reply.UnchangedComponents)+len(reply.IndependentSources) != 0 {
		t.Fatal("partial classification")
	}
	check()
}
