package addons

import (
	"context"
	"regexp"
	"strings"

	"connectrpc.com/connect"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

// Secret values only live in protected storage. Rotate by changing a pointer,
// then retry deletion of unreachable versions across server restarts.
func (d *state) eraseKey(id string) {
	if ref := d.Keys[id]; ref != "" {
		d.Garbage = append(d.Garbage, ref)
		delete(d.Keys, id)
	}
}
func (s *Service) collect(ctx context.Context) {
	if s.secrets == nil {
		return
	}
	d, err := s.snapshot(ctx)
	if err != nil || len(d.Garbage) == 0 {
		return
	}
	deleted := map[string]bool{}
	for _, ref := range d.Garbage {
		if s.secrets.DeleteSecret(ctx, ref) == nil {
			deleted[ref] = true
		}
	}
	if len(deleted) == 0 {
		return
	}
	_ = s.change(ctx, func(d *state) error {
		keep := d.Garbage[:0]
		for _, ref := range d.Garbage {
			if !deleted[ref] {
				keep = append(keep, ref)
			}
		}
		d.Garbage = keep
		return nil
	})
}
func (s *Service) SaveAddonKey(ctx context.Context, r *connect.Request[web.SaveAddonKeyRequest]) (*connect.Response[web.SaveAddonKeyResponse], error) {
	id, value := r.Msg.Id, r.Msg.Value
	d, err := s.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	a := d.find(id)
	if a.GetInstalled() == nil || a.Manifest.Key == nil || blocked(a) {
		return nil, refused("This installation cannot accept a key.")
	}
	if strings.TrimSpace(value) == "" || len(value) > 8192 || strings.ContainsAny(value, "\r\n\x00") {
		return nil, bad("Enter a valid key.")
	}
	if pattern := a.Manifest.Key.GetPattern(); pattern != "" {
		if ok, err := regexp.MatchString(pattern, value); err != nil || !ok {
			return nil, bad("Check the format of the key.")
		}
	}
	ref := "addons/" + randomID()
	if s.secrets == nil || s.secrets.WriteSecret(ctx, ref, []byte(value)) != nil {
		return nil, refused("Protected storage is unavailable.")
	}
	err = s.change(ctx, func(current *state) error {
		if !proto.Equal(a, current.find(id)) {
			return refused("The installation changed. Try again.")
		}
		current.eraseKey(id)
		current.Keys[id] = ref
		return nil
	})
	if err != nil {
		// A failed commit can be ambiguous. Only delete if the pointer did not commit.
		if check, e := s.snapshot(ctx); e == nil && check.Keys[id] != ref {
			_ = s.secrets.DeleteSecret(ctx, ref)
		}
		return nil, err
	}
	s.collect(ctx)
	return connect.NewResponse(&web.SaveAddonKeyResponse{}), nil
}
func (s *Service) RemoveAddonKey(ctx context.Context, r *connect.Request[web.RemoveAddonKeyRequest]) (*connect.Response[web.RemoveAddonKeyResponse], error) {
	err := s.change(ctx, func(d *state) error {
		if d.find(r.Msg.Id).GetInstalled() == nil {
			return missing()
		}
		d.eraseKey(r.Msg.Id)
		return nil
	})
	if err == nil {
		s.collect(ctx)
	}
	return connect.NewResponse(&web.RemoveAddonKeyResponse{}), err
}
