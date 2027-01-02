package repositoryimport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"google.golang.org/protobuf/proto"
)

const (
	setupFile = ".lgtm/studio.json"
	guideFile = ".lgtm/repository.md"
	flowArea  = "integration"
)

var ErrCandidate = errors.New("incomplete or changed repository import candidate")

// ReviewOutput is one unit of change. Area groups related outputs into an
// assignment. Files includes source inputs as well as any produced files.
// Evidence names the runner's check receipts, including failed baselines.
// Each receipt identifies the inputs actually checked. A deferred or skipped
// item records the owner's reason in Omission and claims no evidence.
type ReviewOutput struct {
	ID, Area                  string
	Files, DependsOn, Authors []string
	Evidence                  map[string]string
	Omission                  string
	Incomplete                bool // the inventory cannot bound this output's dependencies
}

// Source is the original pinned revision. Scope is the revision of the
// owner's choices. Authors includes investigators and other contributors.
type CandidateSpec struct {
	Project, Source, Scope string
	Authors                []string
	Outputs                []ReviewOutput
}

// Candidate is a journal value. Commit identifies the complete tree, including
// file modes. Files binds selected paths to Git object names without opening
// drawings or relying on working files. Digest covers the frozen manifest.
type Candidate struct {
	CandidateSpec
	Commit, Digest, SourceDelta string
	Previews                    []string
	Files                       map[string]string
}

// All inputs to this function consist of JSON values with string keys.
func manifestDigest(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (c Candidate) digest() string {
	c.Digest = ""
	return manifestDigest(c)
}

func (c Candidate) valid() bool {
	return c.Files[setupFile] != "" && c.Commit != "" && c.Digest == c.digest()
}

func reviewKey(key string) bool { return utf8.ValidString(key) && validKey(key) }

func sortedCopy(list []string) []string {
	out := append([]string(nil), list...)
	slices.Sort(out)
	return slices.Compact(out)
}

func cloneOutput(o ReviewOutput) ReviewOutput {
	o.Files = sortedCopy(o.Files)
	o.DependsOn = sortedCopy(o.DependsOn)
	o.Authors = sortedCopy(o.Authors)
	o.Evidence = maps.Clone(o.Evidence)
	return o
}

func prepareSpec(spec CandidateSpec) (CandidateSpec, error) {
	if !reviewKey(spec.Project) || !reviewKey(spec.Source) || !reviewKey(spec.Scope) || len(spec.Outputs) == 0 || len(spec.Outputs) > maxItems {
		return CandidateSpec{}, ErrCandidate
	}
	spec.Authors = sortedCopy(spec.Authors)
	spec.Outputs = slices.Clone(spec.Outputs)
	seen := map[string]bool{}
	for i, out := range spec.Outputs {
		if !reviewKey(out.ID) || !reviewKey(out.Area) || out.Area == flowArea || seen[out.ID] {
			return CandidateSpec{}, ErrCandidate
		}
		seen[out.ID] = true
		if out.Omission != "" {
			if !reviewKey(out.Omission) || len(out.Evidence) > 0 || len(out.Files) > 0 {
				return CandidateSpec{}, ErrCandidate
			}
			out.Evidence = nil
		} else if len(out.Evidence) == 0 {
			return CandidateSpec{}, ErrCandidate
		}
		for name, value := range out.Evidence {
			if !reviewKey(name) || !reviewKey(value) {
				return CandidateSpec{}, ErrCandidate
			}
		}
		for _, name := range out.Files {
			if !utf8.ValidString(name) || checkout.ValidPath(name) != nil || strings.ContainsAny(name, "\\\n\r\t") {
				return CandidateSpec{}, ErrCandidate
			}
		}
		spec.Outputs[i] = cloneOutput(out)
	}
	for _, o := range spec.Outputs {
		for _, dep := range o.DependsOn {
			if !seen[dep] {
				return CandidateSpec{}, ErrCandidate
			}
		}
		for _, id := range o.Authors {
			if !reviewKey(id) {
				return CandidateSpec{}, ErrCandidate
			}
		}
	}
	for _, id := range spec.Authors {
		if !reviewKey(id) {
			return CandidateSpec{}, ErrCandidate
		}
	}
	slices.SortFunc(spec.Outputs, func(a, b ReviewOutput) int { return strings.Compare(a.ID, b.ID) })
	return spec, nil
}

func candidateFiles(ctx context.Context, repo *checkout.Checkout, head string, spec CandidateSpec, design string, screens, deferred []string, guide bool) (map[string]string, error) {
	if _, err := repo.ResolveObjects(ctx, &link.ResolveObjects{Commit: spec.Source}); err != nil {
		return nil, err
	}
	files := map[string]string{}
	omitted := map[string]bool{}
	for _, o := range spec.Outputs {
		for _, file := range o.Files {
			files[file] = ""
		}
		if o.Omission != "" {
			omitted[o.ID] = true
		}
	}
	for _, part := range deferred {
		if !omitted[part] {
			return nil, ErrCandidate
		}
	}
	for _, file := range append(slices.Clone(screens), design) {
		if _, ok := files[file]; file != "" && !ok {
			return nil, ErrCandidate
		}
	}
	if _, ok := files[guideFile]; guide && !ok {
		return nil, ErrCandidate
	}
	objects, ok := repo.ImportFiles(ctx, head, slices.Sorted(maps.Keys(files)))
	if !ok {
		return nil, ErrCandidate
	}
	return objects, nil
}

// CommitCandidate is the writer's final setup step. It only accepts an
// automatic import request. Permission and lease checks belong to the owner
// of the checkout. A recovered commit goes straight to FreezeCandidate.
func CommitCandidate(ctx context.Context, repo *checkout.Checkout, setup *link.CommitSetup, spec CandidateSpec) (Candidate, error) {
	if repo == nil || setup.GetImportBranch() == "" || setup.TriggerBranch != "" || setup.LocalTargetBranch != "" || setup.LocalImportCommit != "" || setup.AssetsSize != 0 {
		return Candidate{}, ErrCandidate
	}
	req := proto.CloneOf(setup)
	spec, err := prepareSpec(spec)
	if err != nil {
		return Candidate{}, err
	}
	if _, err = candidateFiles(ctx, repo, req.Head, spec, req.Design, req.Screens, req.DeferredParts, req.RequireGuide); err != nil {
		return Candidate{}, err
	}
	committed, err := repo.CommitSetup(ctx, req)
	if err != nil {
		return Candidate{}, err
	}
	return FreezeCandidate(ctx, repo, committed.Commit, spec)
}

// FreezeCandidate resolves a saved setup and every selected output at the
// exact commit. It neither advances a ref nor consults the working tree.
func FreezeCandidate(ctx context.Context, repo *checkout.Checkout, commit string, spec CandidateSpec) (Candidate, error) {
	if repo == nil {
		return Candidate{}, ErrCandidate
	}
	spec, err := prepareSpec(spec)
	if err != nil {
		return Candidate{}, err
	}
	inv, err := repo.SetupAt(ctx, commit)
	if err != nil {
		return Candidate{}, err
	}
	if inv.Invalid || inv.SetupObject == "" || inv.StaleAssets != "" {
		return Candidate{}, ErrCandidate
	}
	files, err := candidateFiles(ctx, repo, commit, spec, inv.Design, inv.Screens, inv.OutstandingParts, inv.RepositoryGuide != "")
	if err != nil {
		return Candidate{}, err
	}
	files[setupFile] = inv.SetupObject
	// SetupAt has checked every recorded asset. Include even the transitive
	// resources that the preview reader discovered while assembling setup.
	var doc struct{ Objects map[string]string }
	err = repo.ImportSources(ctx, commit, []string{setupFile}, func(_ string, data []byte) error { return json.Unmarshal(data, &doc) })
	if err != nil {
		return Candidate{}, err
	}
	for path, id := range doc.Objects {
		if actual, ok := files[path]; ok && actual != id {
			return Candidate{}, ErrCandidate
		}
		files[path] = id
	}
	// Receipts can legitimately repeat after a repair. Bind each file-backed
	// output to what Git actually saved, independently of any caller labels.
	for _, out := range spec.Outputs {
		if len(out.Files) == 0 {
			continue
		}
		objects := make(map[string]string, len(out.Files))
		for _, path := range out.Files {
			objects[path] = files[path]
		}
		out.Evidence["savedFiles"] = manifestDigest(objects)
	}
	c := Candidate{CandidateSpec: spec, Commit: commit, Files: files, Previews: sortedCopy(inv.Screens), SourceDelta: repo.ImportSourceDelta(ctx, spec.Source, commit, files)}
	c.Digest = c.digest()
	return c, nil
}
