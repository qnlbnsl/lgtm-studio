package addons

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/Masterminds/semver/v3"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"google.golang.org/protobuf/proto"
)

func compatible(version, constraint string) bool {
	if constraint == "" {
		return true
	}
	v, err := semver.StrictNewVersion(version)
	if err != nil {
		return false
	}
	c, err := semver.NewConstraint(constraint)
	return err == nil && c.Check(v)
}

func blocked(a *web.Addon) bool {
	return a.GetRemoval().GetLevel() == "critical" || a.NeedsStudio != nil
}
func (d *state) derive() {
	for _, a := range d.catalog.Addons {
		a.NeedsStudio = nil
		if !compatible(api.Version, a.Manifest.Studio) {
			a.NeedsStudio = proto.String(a.Manifest.Studio)
		}
		if a.Shipped {
			a.Listed = true
		}
	}
	seen := map[string]bool{}
	var resolve func(*web.Addon) bool
	resolve = func(a *web.Addon) bool {
		i := a.GetInstalled()
		if i == nil {
			return false
		}
		if seen[a.Id] {
			return i.Effective == "on"
		}
		seen[a.Id] = true
		i.Effective = "needs"
		i.MissingNeeds = nil
		i.Key = nil
		if a.Manifest.Key != nil {
			i.Key = &web.AddonKeyState{Has: d.Keys[a.Id] != ""}
		}
		for _, need := range a.Manifest.Needs {
			dep := d.find(need.Id)
			if !resolve(dep) || !compatible(dep.Manifest.Version, need.GetVersion()) {
				name := need.Id
				if dep != nil {
					name = dep.Manifest.Name
				}
				i.MissingNeeds = append(i.MissingNeeds, &web.AddonReference{Id: need.Id, Name: name})
			}
		}
		switch {
		case blocked(a):
			i.Effective = "blocked"
		case i.Desired != "on":
			i.Effective = "off"
		case i.Key != nil && !i.Key.Has:
			i.Effective = "needs_key"
		case len(i.MissingNeeds) == 0:
			i.Effective = "on"
		}
		return i.Effective == "on"
	}
	for _, a := range d.catalog.Addons {
		resolve(a)
	}
}

func (d *state) installation(a *web.Addon) *web.Installation {
	src := d.Sources[a.Id]
	origin, label := src.Origin, src.Path
	if a.Shipped {
		origin, label = "shipped", "Ships with Studio"
	}
	folder := origin == "template" || origin == "folder"
	if folder {
		label = "Local folder"
	}
	where := "browser"
	if a.Id == "studio-mcp" {
		where = "server"
	}
	var revision *string
	if src.Commit != "" {
		revision = &src.Commit
	}
	return &web.Installation{Revision: revision, Origin: origin, SourceLabel: label, MadeByMe: folder, Version: a.Manifest.Version, Desired: "off", RunsOn: &web.AddonLocation{Where: where}}
}

type activation struct {
	plan     *web.Staged
	order    []*web.Addon
	manifest *web.Manifest
	grant    string
	prompt   bool
}

func moreAccess(plan *web.Staged, m, old *web.Manifest) bool {
	prompt := false
	for _, p := range m.May {
		if !slices.Contains(old.GetMay(), p) {
			if !slices.Contains(plan.NewPermissions, p) {
				plan.NewPermissions = append(plan.NewPermissions, p)
			}
			if !strings.HasSuffix(p, ".read") {
				prompt = true
			}
		}
	}
	for _, n := range m.Network {
		if !slices.ContainsFunc(old.GetNetwork(), func(v *web.AddonNetwork) bool { return proto.Equal(v, n) }) {
			plan.NewNetwork = append(plan.NewNetwork, n)
			prompt = true
		}
	}
	return prompt || m.Key != nil && !proto.Equal(m.Key, old.GetKey())
}

// Resolve the whole dependency graph against the same catalog snapshot.
// Include the installed state and immutable package pins in the confirmation.
func (d *state) prepare(id, action string) (*activation, error) {
	a := d.find(id)
	if a == nil {
		return nil, missing()
	}
	if (action == "add") != (a.Installed == nil) {
		return nil, refused("The installation changed. Reopen the add-on.")
	}
	m := a.Manifest
	if action == "update" {
		m = &web.Manifest{}
		if a.Offer == nil || proto.Unmarshal(d.Sources[id].Pending, m) != nil || m.Id != id {
			return nil, refused("There is no update to install.")
		}
	}
	x := &activation{manifest: m, plan: &web.Staged{Version: m.Version}, prompt: action == "add" && !a.Listed}
	visited := map[string]bool{}
	var evidence []string
	var visit func(*web.Addon, *web.Manifest) error
	visit = func(b *web.Addon, candidate *web.Manifest) error {
		if done, ok := visited[b.Id]; ok {
			if !done {
				return refused("The add-on has a dependency loop.")
			}
			return nil
		}
		visited[b.Id] = false
		if b.GetRemoval().GetLevel() == "critical" || !compatible(api.Version, candidate.Studio) {
			return refused("This version cannot run in this Studio.")
		}
		if err := d.validateWidgets(candidate); err != nil {
			return err
		}
		for _, n := range candidate.Needs {
			dep := d.find(n.Id)
			if dep == nil || (dep.Installed == nil && !dep.Listed) || !compatible(dep.Manifest.Version, n.GetVersion()) {
				return refused("A required add-on is unavailable at the requested version.")
			}
			if err := visit(dep, dep.Manifest); err != nil {
				return err
			}
		}
		visited[b.Id] = true
		data, err := proto.MarshalOptions{Deterministic: true}.Marshal(b)
		if err != nil {
			return err
		}
		pin, _ := json.Marshal(d.Sources[b.Id])
		evidence = append(evidence, hash(data), hash(pin))
		if b != a && b.GetInstalled().GetEffective() == "on" {
			return nil
		}
		x.order = append(x.order, b)
		x.plan.Activations = append(x.plan.Activations, &web.AddonReference{Id: b.Id, Name: candidate.Name})
		var previous *web.Manifest
		if b.Installed != nil && (b.Installed.Desired == "on" || action == "update" && b == a) {
			previous = b.Manifest
		}
		if moreAccess(x.plan, candidate, previous) {
			x.prompt = true
		}
		if candidate.Key != nil && (d.Keys[b.Id] == "" || !proto.Equal(candidate.Key, b.Manifest.Key)) {
			x.plan.KeysNeeded = append(x.plan.KeysNeeded, b.Id)
		}
		return nil
	}
	if err := visit(a, m); err != nil {
		return nil, err
	}
	x.prompt = x.prompt || len(x.order) > 1
	x.grant = hash([]byte(strings.Join(evidence, "")))
	return x, nil
}

func (d *state) stage(ctx context.Context, id, action string, x *activation) *web.Staged {
	x.plan.Digest = randomID()
	d.Plans[id] = approval{Digest: x.plan.Digest, Session: session(ctx), Action: action, Grant: x.grant, Until: time.Now().Add(10 * time.Minute)}
	return x.plan
}

func (d *state) authorize(ctx context.Context, id, action, token string, x *activation) error {
	saved, ok := d.Plans[id]
	if !ok || token == "" || saved.Digest != token || saved.Session != session(ctx) || saved.Action != action || saved.Grant != x.grant || !time.Now().Before(saved.Until) {
		return refused("The approval expired or the add-on changed. Review it again.")
	}
	return nil
}

// activate returns the plan that needs the owner's approval, or the packages that the desktop must
// download first. It changes nothing in both cases.
func (s *Service) activate(ctx context.Context, id, action, token string, packages []*web.AddonPackage) (*web.Staged, []*web.AddonPin, error) {
	before, err := s.snapshot(ctx)
	if err != nil {
		return nil, nil, err
	}
	x, err := before.prepare(id, action)
	if err != nil {
		return nil, nil, err
	}
	if token != "" {
		if err = before.authorize(ctx, id, action, token, x); err != nil {
			return nil, nil, err
		}
	}
	stage := x.prompt && token == ""
	if !stage {
		var needed []*web.AddonPin
		for _, a := range x.order {
			if before.Sources[a.Id].Origin != "index" || (a.Installed != nil && !(a.Id == id && action == "update")) {
				continue
			}
			m := a.Manifest
			if a.Id == id {
				m = x.manifest
			}
			src := before.Sources[a.Id]
			missing, err := missingPackage(src, m, packages)
			if err != nil {
				return nil, nil, err
			}
			if missing {
				needed = append(needed, &web.AddonPin{GitLink: src.Path, Commit: src.Commit, Sha256: src.Digest})
			}
		}
		if len(needed) > 0 {
			return nil, needed, nil
		}
	}
	var plan *web.Staged
	err = s.change(ctx, func(d *state) error {
		now, err := d.prepare(id, action)
		if err != nil {
			return err
		}
		if now.grant != x.grant {
			return refused("The add-on changed. Review it again.")
		}
		if stage {
			plan = d.stage(ctx, id, action, now)
			return nil
		}
		if token != "" {
			if err := d.authorize(ctx, id, action, token, now); err != nil {
				return err
			}
		}
		for _, a := range now.order {
			delete(d.Plans, a.Id)
			if a.Id == id && action == "update" {
				if !proto.Equal(now.manifest.Key, a.Manifest.Key) {
					d.eraseKey(id)
				}
				a.Manifest = now.manifest
				a.Installed.Version = a.Manifest.Version
				a.Installed.Revision = a.Offer.Revision
				a.Offer = nil
				src := d.Sources[id]
				src.Pending = nil
				d.Sources[id] = src
				continue
			}
			if a.Installed == nil {
				a.Installed = d.installation(a)
			}
			a.Installed.Desired = "on"
		}
		return nil
	})
	return plan, nil, err
}

func (s *Service) AddAddon(ctx context.Context, r *connect.Request[web.AddAddonRequest]) (*connect.Response[web.AddAddonResponse], error) {
	p, needed, e := s.activate(ctx, r.Msg.Id, "add", r.Msg.GetApprove(), r.Msg.Packages)
	return connect.NewResponse(&web.AddAddonResponse{Staged: p, Needed: needed}), e
}
func (s *Service) UpdateAddon(ctx context.Context, r *connect.Request[web.UpdateAddonRequest]) (*connect.Response[web.UpdateAddonResponse], error) {
	p, needed, e := s.activate(ctx, r.Msg.Id, "update", r.Msg.GetApprove(), r.Msg.Packages)
	return connect.NewResponse(&web.UpdateAddonResponse{Staged: p, Needed: needed}), e
}
func (s *Service) SetAddonOn(ctx context.Context, r *connect.Request[web.SetAddonOnRequest]) (*connect.Response[web.SetAddonOnResponse], error) {
	id := r.Msg.Id
	if r.Msg.On {
		p, needed, e := s.activate(ctx, id, "on", r.Msg.GetApprove(), r.Msg.Packages)
		return connect.NewResponse(&web.SetAddonOnResponse{Staged: p, Needed: needed}), e
	}
	err := s.change(ctx, func(d *state) error {
		a := d.find(id)
		if a.GetInstalled() == nil {
			return missing()
		}
		a.Installed.Desired = "off"
		if a.Shipped && a.Manifest.Kind == "voice" {
			d.voiceChoices(id).Epoch++
		}
		delete(d.Plans, id)
		return nil
	})
	return connect.NewResponse(&web.SetAddonOnResponse{}), err
}
func (s *Service) RemoveAddon(ctx context.Context, r *connect.Request[web.RemoveAddonRequest]) (*connect.Response[web.RemoveAddonResponse], error) {
	id := r.Msg.Id
	if id == "studio-mcp" {
		return nil, refused("Turn off this service instead.")
	}
	err := s.change(ctx, func(d *state) error {
		a := d.find(id)
		if a == nil {
			return missing()
		}
		d.eraseKey(id)
		delete(d.Voices, id)
		delete(d.Plans, id)
		if !a.Listed {
			d.drop(id)
			return nil
		}
		if src := d.Sources[id]; len(src.Pending) > 0 {
			if err := proto.Unmarshal(src.Pending, a.Manifest); err != nil {
				return err
			}
			src.Pending = nil
			d.Sources[id] = src
		}
		a.Offer = nil
		a.Installed = nil
		return nil
	})
	if err == nil {
		s.collect(ctx)
	}
	return connect.NewResponse(&web.RemoveAddonResponse{}), err
}
