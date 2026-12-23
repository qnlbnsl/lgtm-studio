package machines

import (
	"context"
	"encoding/base64"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// WithEnrollment adds installer metadata and, only on a local server, a runner listener.
func (s *Service) WithEnrollment(access *RunnerAccess, digest string) *Service {
	service := *s
	service.access = access
	service.installerDigest = digest
	return &service
}

func (s *Service) GetRunnerEnrollment(ctx context.Context, _ *connect.Request[lgtmv1.GetRunnerEnrollmentRequest]) (*connect.Response[lgtmv1.GetRunnerEnrollmentResponse], error) {
	info := &lgtmv1.GetRunnerEnrollmentResponse{InstallerSha256: s.installerDigest}
	if s.access != nil {
		info.Local = true
		addresses, active, configured, leaf := s.access.snapshot()
		info.Addresses, info.ActiveAddress, info.ConfiguredAddress = addresses, active, configured
		if leaf != nil {
			info.CertificatePem = string(publicCertificate(leaf))
			info.PublicKeyPin = base64.StdEncoding.EncodeToString(runnerPin(leaf))
		}
	} else {
		info.HostAddress = s.tokens.hostAddress()
		page, _ := api.PlainPageOrigin(ctx)
		address, err := s.tokens.joinAddress(ctx, page)
		if err != nil {
			return nil, recordError(err)
		}
		if remoteAddress(address) {
			info.Addresses = []string{address}
		}
	}
	reply := connect.NewResponse(info)
	reply.Header().Set("Cache-Control", "no-store")
	return reply, nil
}

func (s *Service) SetRunnerAccess(_ context.Context, req *connect.Request[lgtmv1.SetRunnerAccessRequest]) (*connect.Response[lgtmv1.SetRunnerAccessResponse], error) {
	if s.access == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("Configure the dedicated server's published address on its host."))
	}
	if req.Msg.Address == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("Choose a network address or explicitly turn off runner access."))
	}
	if err := s.access.set(req.Msg.GetAddress()); err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewResponse(&lgtmv1.SetRunnerAccessResponse{}), nil
}

// The dedicated stack keeps its original gateway port open for machine streams
// even if the website moves. Never infer a loopback endpoint from a proxy or page.
func (t *Tokens) hostAddress() string {
	address, err := NormalizeAddress(t.issuer.PublicURL)
	if err != nil {
		return ""
	}
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	if u.Hostname() == "localhost" || ip.IsLoopback() {
		return address
	}
	return ""
}

var errConfirmAddress = errors.New("Select and confirm an available address for the other computer.")

// createInvitation checks the same server-owned address that will be encoded in the
// invitation. A caller cannot supply an arbitrary download host or a different proxy path.
func (s *Service) createInvitation(ctx context.Context, confirmed *string, sameHost bool, with func(context.Context, *store.Tx, string) error) (NewToken, error) {
	if sameHost {
		if s.access != nil || confirmed == nil || *confirmed == "" || *confirmed != s.tokens.hostAddress() {
			return NewToken{}, errConfirmAddress
		}
		return s.tokens.issue(ctx, *confirmed, false, nil, with)
	}
	if s.access != nil {
		s.access.mu.Lock()
		defer s.access.mu.Unlock()
		if confirmed == nil || *confirmed == "" || *confirmed != s.access.active ||
			s.access.leaf == nil || !strings.HasPrefix(*confirmed, "https://") || !slices.Contains(s.access.addresses(), *confirmed) {
			return NewToken{}, errConfirmAddress
		}
		return s.tokens.issue(ctx, *confirmed, false, runnerPin(s.access.leaf), with)
	}
	page, _ := api.PlainPageOrigin(ctx)
	address, err := s.tokens.joinAddress(ctx, page)
	if err != nil {
		return NewToken{}, err
	}
	// Preserve older dedicated websites that send an empty request.
	if confirmed != nil && (*confirmed != address || !remoteAddress(address)) {
		return NewToken{}, errConfirmAddress
	}
	return s.tokens.issue(ctx, address, false, nil, with)
}

var (
	hostLabel    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	numericLabel = regexp.MustCompile(`^[0-9]+$`)
	pathSegment  = regexp.MustCompile(`^[a-zA-Z0-9._~-]+$`)
)

// The server cannot test a route from another machine. Exclude addresses that
// cannot name a remote host, without resolving or dialing a user-supplied name.
func remoteAddress(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		strings.ContainsAny(address, "?#%\\") || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if u.Port() != "" {
		port, err := strconv.ParseUint(u.Port(), 10, 16)
		if err != nil || port == 0 {
			return false
		}
	}
	if u.Path != "" {
		for part := range strings.SplitSeq(strings.TrimPrefix(u.Path, "/"), "/") {
			if !pathSegment.MatchString(part) || part == "." || part == ".." {
				return false
			}
		}
	}
	host := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.IsGlobalUnicast() && !(ip.Is4() && ip.As4()[0] == 0)
	}
	host = strings.TrimSuffix(host, ".")
	if len(host) > 253 || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.ContainsAny(u.Host, "[]") {
		return false
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	last := labels[len(labels)-1]
	return !numericLabel.MatchString(last) && !strings.HasPrefix(last, "0x")
}
