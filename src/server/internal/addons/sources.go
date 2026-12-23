package addons

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"connectrpc.com/connect"
	"github.com/Masterminds/semver/v3"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/addonpkg"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var (
	revisionID = regexp.MustCompile(`^[a-f0-9]{40}$`)
	digestID   = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// Run removes the keys that no add-on uses any more.
func (s *Service) Run(ctx context.Context) { s.collect(ctx) }

// received checks a package that the desktop downloaded. It never fetches anything itself.
func received(p *web.AddonPackage) (*web.Manifest, error) {
	if _, _, err := addonpkg.Repository(p.GetGitLink()); err != nil || !revisionID.MatchString(p.Commit) || !digestID.MatchString(p.Sha256) {
		return nil, bad("Choose a public HTTPS repository on github.com or gitlab.com.")
	}
	m, err := addonpkg.Parse(p.Manifest)
	if err != nil || !addonpkg.PublicID(m.Id) {
		return nil, bad("The repository must contain a valid widget or dashboard manifest.")
	}
	return m, nil
}

// missingPackage reports whether the desktop still has to download the pinned revision.
// A package that carries the pin with another manifest is refused.
func missingPackage(src source, m *web.Manifest, packages []*web.AddonPackage) (bool, error) {
	for _, p := range packages {
		if p.GetGitLink() != src.Path || p.Commit != src.Commit || p.Sha256 != src.Digest {
			continue
		}
		got, err := received(p)
		if err != nil || !proto.Equal(got, m) || !addonpkg.Equivalent(src.Raw, p.Manifest) {
			return false, refused("The downloaded package does not match the reviewed one.")
		}
		return false, nil
	}
	return true, nil
}

// ReportAddonCatalog takes the public list and the newer Git packages that the desktop read.
func (s *Service) ReportAddonCatalog(ctx context.Context, r *connect.Request[web.ReportAddonCatalogRequest]) (*connect.Response[web.ReportAddonCatalogResponse], error) {
	var index *addonpkg.Index
	switch r.Msg.State {
	case "missing", "off":
	case "current":
		var err error
		if index, err = addonpkg.ParseIndex(r.Msg.List); err != nil {
			return nil, bad("The add-on list is not valid.")
		}
	default:
		return nil, bad("Choose current, missing or off for the add-on list.")
	}
	manifests := make([]*web.Manifest, len(r.Msg.Packages))
	for i, p := range r.Msg.Packages {
		m, err := received(p)
		if err != nil {
			return nil, err
		}
		manifests[i] = m
	}
	err := s.change(ctx, func(d *state) error {
		if r.Msg.State == "missing" {
			if d.catalog.Index.ReadAt != nil {
				d.catalog.Index.State = "stale"
			}
		} else if err := d.applyIndex(index); err != nil {
			return err
		}
		for i, p := range r.Msg.Packages {
			m := manifests[i]
			a, src := d.find(m.Id), d.Sources[m.Id]
			if a.GetInstalled() == nil || src.Origin != "git" || src.Path != p.GitLink {
				continue
			}
			known, err := knownCommit(a, src, p.Commit)
			if err != nil {
				return err
			}
			if known != nil && !proto.Equal(known, m) {
				return refused("The downloaded package does not match the known one.")
			}
			if known != nil || !newer(m.Version, a.Manifest.Version) {
				continue
			}
			src.Commit, src.Digest = p.Commit, p.Sha256
			if err := stageOffer(a, &src, m); err != nil {
				return err
			}
			d.Sources[m.Id] = src
		}
		return nil
	})
	return connect.NewResponse(&web.ReportAddonCatalogResponse{}), err
}

// knownCommit returns the manifest of a commit that is installed or offered, or nil for another
// commit. A commit names its content, so its manifest never changes.
func knownCommit(a *web.Addon, src source, commit string) (*web.Manifest, error) {
	if commit == a.Installed.GetRevision() {
		return a.Manifest, nil
	}
	if a.Offer == nil || commit != src.Commit {
		return nil, nil
	}
	m := &web.Manifest{}
	return m, proto.Unmarshal(src.Pending, m)
}

func newer(next, prev string) bool {
	v, e := semver.StrictNewVersion(next)
	w, f := semver.StrictNewVersion(prev)
	return e == nil && f == nil && v.GreaterThan(w)
}
func (d *state) applyIndex(index *addonpkg.Index) error {
	// Never let an older or republished snapshot silently clear a stored block.
	if index != nil {
		raw, err := json.Marshal(index)
		if err != nil {
			return err
		}
		digest := hash(raw)
		if previous := d.catalog.Index.Generated; previous != nil {
			if index.Generated.Before(previous.AsTime()) || (index.Generated.Equal(previous.AsTime()) && digest != d.IndexDigest) {
				d.catalog.Index.State = "stale"
				return nil
			}
		}
		d.IndexDigest = digest
	}
	for id, src := range d.Sources {
		if src.Origin != "index" {
			continue
		}
		a := d.find(id)
		if a.Installed == nil {
			d.drop(id)
			continue
		}
		a.Offer = nil
		a.Listed = false
		src.Pending = nil
		d.Sources[id] = src
	}
	d.catalog.Recommended = nil
	if index == nil {
		d.catalog.Index.State = "off"
		return nil
	}
	d.catalog.Index = &web.AddonIndex{State: "current", Generated: timestamppb.New(index.Generated), ReadAt: timestamppb.Now()}
	for _, e := range index.Addons {
		id := e.Manifest.Id
		if !addonpkg.PublicID(id) {
			continue
		}
		a := d.find(id)
		src := source{Origin: "index", Path: e.Source, Tag: e.Tag, Commit: e.Commit, Digest: e.SHA256, Raw: e.ManifestJSON, Published: e.Published}
		if a == nil {
			a = &web.Addon{Id: id, Manifest: e.Manifest}
			d.catalog.Addons = append(d.catalog.Addons, a)
		} else {
			old := d.Sources[id]
			if old.Origin != "index" || old.Path != src.Path {
				continue
			}
			if newer(e.Manifest.Version, a.Manifest.Version) {
				if err := stageOffer(a, &src, e.Manifest); err != nil {
					return err
				}
			} else if !proto.Equal(a.Manifest, e.Manifest) {
				continue
			}
		}
		a.Listed = true
		a.Published = proto.String(e.Published)
		d.Sources[id] = src
	}
	for _, id := range index.Recommended {
		if a := d.find(id); a != nil && a.Listed {
			d.catalog.Recommended = append(d.catalog.Recommended, id)
		}
	}
	for _, a := range d.catalog.Addons {
		if d.Sources[a.Id].Origin == "index" {
			a.Removal = nil
		}
	}
	for _, r := range index.Removed {
		a := d.find(r.ID)
		if a == nil || d.Sources[r.ID].Origin != "index" {
			continue
		}
		a.Removal = &web.AddonRemoval{Level: r.Level, Reason: r.Reason, Since: r.Since}
		if r.Level == "critical" && a.Installed != nil {
			a.Installed.Desired = "off"
		}
	}
	return nil
}
func stageOffer(a *web.Addon, src *source, m *web.Manifest) error {
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	if err != nil {
		return err
	}
	src.Pending = data
	a.Offer = &web.AddonOffer{Version: m.Version, AsksForMore: moreAccess(&web.Staged{}, m, a.Manifest)}
	if src.Commit != "" {
		a.Offer.Revision = proto.String(src.Commit)
	}
	return nil
}
func (s *Service) offer(ctx context.Context, src source, previous, m *web.Manifest) error {
	return s.change(ctx, func(d *state) error {
		a := d.find(m.Id)
		now := d.Sources[m.Id]
		if a.GetInstalled() == nil || now.Origin != src.Origin || now.Path != src.Path || now.Machine != src.Machine || !proto.Equal(previous, a.Manifest) {
			return refused("The installation changed. Refresh it again.")
		}
		if err := stageOffer(a, &now, m); err != nil {
			return err
		}
		d.Sources[m.Id] = now
		return nil
	})
}
func (s *Service) folder(ctx context.Context, src source, kind, name string) (*web.Manifest, error) {
	if s.folders == nil || src.Machine == "" || strings.TrimSpace(src.Path) == "" || len(src.Path) > 4096 {
		return nil, bad("Choose a connected machine and folder.")
	}
	m, err := s.folders.AddonFolder(ctx, src.Machine, src.Path, kind, name)
	if err != nil {
		return nil, public(err)
	}
	if addonpkg.Validate(m) != nil || !addonpkg.PublicID(m.Id) || kind != "" && m.Kind != kind {
		return nil, bad("The selected folder must contain a valid widget or dashboard manifest.")
	}
	return m, nil
}
func (s *Service) register(ctx context.Context, src source, m *web.Manifest) (*web.Staged, error) {
	var plan *web.Staged
	err := s.change(ctx, func(d *state) error {
		if !addonpkg.PublicID(m.Id) {
			return bad("Choose a different add-on identifier.")
		}
		if a := d.find(m.Id); a != nil {
			if a.Installed != nil || a.Listed || d.Plans[m.Id].Session != session(ctx) {
				return refused("An add-on with this identifier already exists.")
			}
			d.drop(m.Id)
		}
		a := &web.Addon{Id: m.Id, Manifest: m}
		d.Sources[m.Id] = src
		d.catalog.Addons = append(d.catalog.Addons, a)
		if src.Origin == "template" {
			a.Installed = d.installation(a)
			return nil
		}
		x, err := d.prepare(m.Id, "add")
		if err != nil {
			return err
		}
		plan = d.stage(ctx, m.Id, "add", x)
		return nil
	})
	return plan, err
}
func (s *Service) AddAddonFromSource(ctx context.Context, r *connect.Request[web.AddAddonFromSourceRequest]) (*connect.Response[web.AddAddonFromSourceResponse], error) {
	src := source{Origin: "folder", Machine: r.Msg.GetMachineId(), Path: r.Msg.GetFolder()}
	var m *web.Manifest
	var err error
	if p := r.Msg.Package; p != nil {
		if src.Machine != "" || src.Path != "" {
			return nil, bad("Choose one source.")
		}
		src = source{Origin: "git", Path: p.GitLink, Commit: p.Commit, Digest: p.Sha256}
		if m, err = received(p); err != nil {
			return nil, err
		}
	} else {
		m, err = s.folder(ctx, src, "", "")
		if err != nil {
			return nil, err
		}
	}
	p, err := s.register(ctx, src, m)
	return connect.NewResponse(&web.AddAddonFromSourceResponse{Id: m.Id, Staged: p}), err
}
func (s *Service) CreateFromTemplate(ctx context.Context, r *connect.Request[web.CreateFromTemplateRequest]) (*connect.Response[web.CreateFromTemplateResponse], error) {
	src := source{Origin: "template", Machine: r.Msg.MachineId, Path: r.Msg.Folder}
	kind := r.Msg.Kind
	if (kind != "widget" && kind != "dashboard") || strings.TrimSpace(r.Msg.Name) == "" || len(r.Msg.Name) > 160 {
		return nil, bad("Choose a widget or dashboard and enter its name.")
	}
	m, err := s.folder(ctx, src, kind, r.Msg.Name)
	if err != nil {
		return nil, err
	}
	_, err = s.register(ctx, src, m)
	return connect.NewResponse(&web.CreateFromTemplateResponse{Id: m.Id}), err
}
func (s *Service) RefreshFolderAddon(ctx context.Context, r *connect.Request[web.RefreshFolderAddonRequest]) (*connect.Response[web.RefreshFolderAddonResponse], error) {
	d, err := s.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	a := d.find(r.Msg.Id)
	if !a.GetInstalled().GetMadeByMe() {
		return nil, missing()
	}
	src := d.Sources[a.Id]
	m, err := s.folder(ctx, src, "", "")
	if err != nil {
		return nil, err
	}
	if m.Id != a.Id {
		return nil, bad("The folder now contains a different add-on.")
	}
	if err = s.offer(ctx, src, a.Manifest, m); err != nil {
		return nil, err
	}
	p, _, err := s.activate(ctx, a.Id, "update", "", nil)
	return connect.NewResponse(&web.RefreshFolderAddonResponse{Staged: p}), err
}
