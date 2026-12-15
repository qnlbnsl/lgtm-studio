package addons

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/Masterminds/semver/v3"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/addonpkg"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/addons/packages"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(24 * time.Hour)
	defer tick.Stop()
	for {
		s.collect(ctx)
		_ = s.refresh(ctx, false)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func verifyRelease(ctx context.Context, src source, m *web.Manifest) error {
	checked, err := packages.LoadEntry(ctx, packages.Entry{Manifest: m, ManifestJSON: src.Raw, Source: src.Path, Commit: src.Commit, SHA256: src.Digest, Tag: src.Tag, Published: src.Published})
	if err != nil || !proto.Equal(checked, m) {
		return refused("Studio could not verify the pinned package and its manifest. Check the release and try again.")
	}
	return nil
}

func (s *Service) refresh(ctx context.Context, manual bool) error {
	if !s.refreshing.CompareAndSwap(false, true) {
		return refused("Studio is already checking for updates.")
	}
	defer s.refreshing.Store(false)
	url := strings.TrimSpace(s.indexURL)
	if url == "" {
		url = packages.DefaultIndex
	}
	var index *packages.Index
	var fetchErr error
	if url != "off" {
		index, fetchErr = packages.FetchIndex(ctx, url)
	}
	err := s.change(ctx, func(d *state) error {
		if fetchErr != nil {
			if d.catalog.Index.ReadAt != nil {
				d.catalog.Index.State = "stale"
			} else {
				d.catalog.Index.State = "missing"
			}
			return nil
		}
		return d.applyIndex(index)
	})
	if err != nil {
		return err
	}
	if manual {
		d, err := s.snapshot(ctx)
		if err != nil {
			return err
		}
		for _, a := range d.catalog.Addons {
			src := d.Sources[a.Id]
			if src.Origin != "git" || a.Installed == nil {
				continue
			}
			m, err := packages.LoadGit(ctx, src.Path, "", "")
			if err != nil || m.Id != a.Id {
				return refused("Studio could not check a Git add-on. Its installed version is unchanged.")
			}
			if newer(m.Version, a.Manifest.Version) {
				if err := s.offer(ctx, src, a.Manifest, m); err != nil {
					return err
				}
			}
		}
	}
	if fetchErr != nil {
		return refused("Studio could not refresh the index. Installed add-ons are still available.")
	}
	return nil
}

func newer(next, prev string) bool {
	v, e := semver.StrictNewVersion(next)
	w, f := semver.StrictNewVersion(prev)
	return e == nil && f == nil && v.GreaterThan(w)
}
func (d *state) applyIndex(index *packages.Index) error {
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
func (s *Service) CheckForAddonUpdates(ctx context.Context, _ *connect.Request[web.CheckForAddonUpdatesRequest]) (*connect.Response[web.CheckForAddonUpdatesResponse], error) {
	return connect.NewResponse(&web.CheckForAddonUpdatesResponse{}), s.refresh(ctx, true)
}

func stageOffer(a *web.Addon, src *source, m *web.Manifest) error {
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	if err != nil {
		return err
	}
	src.Pending = data
	a.Offer = &web.AddonOffer{Version: m.Version, AsksForMore: moreAccess(&web.Staged{}, m, a.Manifest)}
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
	if link := strings.TrimSpace(r.Msg.GetGitLink()); link != "" {
		if src.Machine != "" || src.Path != "" {
			return nil, bad("Choose one source.")
		}
		src = source{Origin: "git", Path: link}
		m, err = packages.LoadGit(ctx, link, "", "")
		if err != nil {
			return nil, bad("Studio could not load a valid widget or dashboard from this public repository.")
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
	p, err := s.activate(ctx, a.Id, "update", "")
	return connect.NewResponse(&web.RefreshFolderAddonResponse{Staged: p}), err
}
