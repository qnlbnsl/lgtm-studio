package settings

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const websiteCheckSeconds = 15

var (
	errWebsitePort     = store.NewDomainError("Choose a website port from 1024 to 65535 that is separate from the display and HTTPS ports.")
	errWebsiteInterval = store.NewDomainError("Choose a browser check interval from 5 to 120 seconds.")
	errWebsiteReceipt  = store.NewDomainError("The deployment receipt does not match the requested website settings.")
)

// WebsiteAccess is the state the host needs to publish the website and verify its receipt.
type WebsiteAccess struct {
	Revision         uint64                `json:"revision"`
	Enabled          bool                  `json:"enabled"`
	Port             uint32                `json:"port"`
	EffectiveEnabled bool                  `json:"effective_enabled"`
	EffectivePort    uint32                `json:"effective_port"`
	OriginalPort     uint32                `json:"original_port"`
	State            lgtmv1.SiteApplyState `json:"state"`
}

// WebsiteReceipt binds a host observation to the settings it read.
type WebsiteReceipt struct {
	Revision uint64 `json:"revision"`
	Action   string `json:"action"`
	Port     uint32 `json:"port"`
}

type websiteRuntime struct {
	apply  sync.Mutex
	access atomic.Pointer[WebsiteAccess]
}

func addressPort(address string) uint32 {
	origin, err := url.Parse(address)
	if err != nil || origin.Hostname() == "" {
		return 0
	}
	if port := origin.Port(); port != "" {
		number, _ := strconv.ParseUint(port, 10, 16)
		return uint32(number)
	}
	if origin.Scheme == "https" {
		return 443
	}
	return 80
}

func moveLoopbackAddress(address string, port uint32) string {
	origin, err := url.Parse(address)
	if err != nil || origin.Scheme != "http" || port == 0 || port == addressPort(address) {
		return address
	}
	host := origin.Hostname()
	if !loopbackHost(host) {
		return address
	}
	origin.Host = net.JoinHostPort(host, strconv.FormatUint(uint64(port), 10))
	return origin.String()
}

func loopbackHost(host string) bool {
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}

func (s *Service) validateWebsiteSettings(next *lgtmv1.ServiceSettings) error {
	if port := next.GetSitePort(); next.SitePort != nil &&
		(port < 1024 || port > 65535 || port == s.options.WebsiteHTTPSPort || slices.Contains(s.options.DisplayPorts, int(port))) {
		return errWebsitePort
	}
	if interval := next.GetSiteCheckIntervalSeconds(); next.SiteCheckIntervalSeconds != nil && (interval < 5 || interval > 120) {
		return errWebsiteInterval
	}
	return nil
}

func websiteStatus(ctx context.Context, q Querier, originalPort uint32) (enabled bool, port uint32, failedRevision *int64, err error) {
	err = q.QueryRow(ctx, "SELECT enabled, port, failed_revision FROM website_access WHERE id = 1").Scan(&enabled, &port, &failedRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, originalPort, nil, nil
	}
	return
}

func (s *Service) websiteAccess(ctx context.Context, q Querier, settings *lgtmv1.ServiceSettings) (WebsiteAccess, error) {
	original := addressPort(s.options.FallbackAddress)
	enabled, port, failed, err := websiteStatus(ctx, q, original)
	if err != nil {
		return WebsiteAccess{}, err
	}
	requestedEnabled, requestedPort := true, original
	if settings.SiteEnabled != nil {
		requestedEnabled = settings.GetSiteEnabled()
	}
	if settings.SitePort != nil {
		requestedPort = settings.GetSitePort()
	}
	state := lgtmv1.SiteApplyState_SITE_APPLY_STATE_APPLIED
	if requestedEnabled != enabled || requestedPort != port {
		state = lgtmv1.SiteApplyState_SITE_APPLY_STATE_PENDING
		if failed != nil && uint64(*failed) == settings.GetRevision() {
			state = lgtmv1.SiteApplyState_SITE_APPLY_STATE_FAILED
		}
	}
	return WebsiteAccess{Revision: settings.GetRevision(), Enabled: requestedEnabled, Port: requestedPort,
		EffectiveEnabled: enabled, EffectivePort: port, OriginalPort: original, State: state}, nil
}

// ReadWebsiteAccess returns the requested and effective host settings from one snapshot.
func (s *Service) ReadWebsiteAccess(ctx context.Context) (WebsiteAccess, error) {
	var access WebsiteAccess
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		next, err := Read(ctx, tx)
		if err != nil {
			return err
		}
		access, err = s.websiteAccess(ctx, tx, next)
		return err
	})
	return access, err
}

// LoadWebsiteAccess initializes request admission and orders session issuance with host applies.
func (s *Service) LoadWebsiteAccess(ctx context.Context) error {
	access, err := s.ReadWebsiteAccess(ctx)
	if err != nil {
		return err
	}
	s.website.access.Store(&access)
	if s.sessions != nil {
		s.sessions.SetWebsiteEnabled(func(ctx context.Context, tx *store.Tx) (bool, error) {
			enabled, _, _, err := websiteStatus(ctx, tx, access.OriginalPort)
			return enabled, err
		})
	}
	return nil
}

// ApplyWebsiteAccess records a verified mapping or failure from the local deployment host.
func (s *Service) ApplyWebsiteAccess(ctx context.Context, receipt WebsiteReceipt) error {
	s.website.apply.Lock()
	defer s.website.apply.Unlock()
	if s.sessions == nil {
		return errWebsiteReceipt
	}
	var saved WebsiteAccess
	err := s.sessions.ChangeWebsiteAccess(ctx, func(ctx context.Context, tx *store.Tx) (bool, error) {
		var revision uint64
		if err := tx.QueryRow(ctx, "SELECT revision FROM service_settings WHERE id = 1 FOR UPDATE").Scan(&revision); err != nil {
			return false, err
		}
		if revision != receipt.Revision {
			return false, errChanged
		}
		next, err := Read(ctx, tx)
		if err != nil {
			return false, err
		}
		saved, err = s.websiteAccess(ctx, tx, next)
		if err != nil {
			return false, err
		}
		var failedRevision *uint64
		switch receipt.Action {
		case "failed":
			if receipt.Port != saved.Port {
				return false, errWebsiteReceipt
			}
			failedRevision = &revision
		case "apply":
			if receipt.Port != saved.Port {
				return false, errWebsiteReceipt
			}
			saved.EffectiveEnabled, saved.EffectivePort = saved.Enabled, saved.Port
		case "recover":
			if receipt.Port != saved.EffectivePort && receipt.Port != saved.OriginalPort {
				return false, errWebsiteReceipt
			}
			saved.EffectiveEnabled, saved.EffectivePort = true, receipt.Port
			if !saved.Enabled || saved.Port != saved.EffectivePort {
				next.SiteEnabled, next.SitePort = proto.Bool(true), proto.Uint32(saved.EffectivePort)
				if _, err := saveRecord(ctx, tx, next); err != nil {
					return false, err
				}
			}
		default:
			return false, errWebsiteReceipt
		}
		if saved.EffectivePort == 0 {
			return false, errWebsiteReceipt
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO website_access (id, enabled, port, failed_revision) VALUES (1, $1, $2, $3)
ON CONFLICT (id) DO UPDATE SET enabled = excluded.enabled, port = excluded.port, failed_revision = excluded.failed_revision`,
			saved.EffectiveEnabled, saved.EffectivePort, failedRevision); err != nil {
			return false, err
		}
		if err := tx.RecordOnce(store.ChangeRef{Topic: topic, Key: recordKey, Change: store.Saved}); err != nil {
			return false, err
		}
		return receipt.Action == "apply" && !saved.EffectiveEnabled, nil
	})
	if err == nil {
		s.website.access.Store(&saved)
	} else {
		var writeErr *store.Error
		if errors.As(err, &writeErr) && writeErr.Outcome() == store.OutcomeUnknown {
			// The host can retry a lost receipt. A fresh read also reconciles this process's request gate.
			if access, readErr := s.ReadWebsiteAccess(ctx); readErr == nil {
				s.website.access.Store(&access)
			}
		}
	}
	return err
}

// CheckWebsiteOrigin admits the moved loopback origin while keeping the configured proxy and HTTPS origins.
func (s *Service) CheckWebsiteOrigin(base *auth.OriginPolicy, req *http.Request) (auth.CookieMode, error) {
	mode, err := base.Check(req)
	access := s.website.access.Load()
	if err == nil || access == nil || access.EffectivePort == access.OriginalPort {
		return mode, err
	}
	moved, makeErr := auth.NewOriginPolicy(moveLoopbackAddress(s.options.FallbackAddress, access.EffectivePort), nil)
	if makeErr != nil {
		return mode, err
	}
	return moved.Check(req)
}

func (s *Service) websiteEnabled() bool {
	access := s.website.access.Load()
	return access == nil || access.EffectiveEnabled
}

// WebsiteGateway answers the gateway's internal admission check and gates the browser API.
func (s *Service) WebsiteGateway(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/internal/website-access" {
			w.Header().Set("Cache-Control", "no-store")
			if !s.websiteEnabled() || !s.websiteHost(req) {
				http.Error(w, "Website unavailable.", http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// The readiness and machine routes remain reachable while the website is off.
		if !s.websiteEnabled() && req.URL.Path != "/healthz" &&
			!strings.HasPrefix(req.URL.Path, "/lgtm.link.v1.") {
			http.Error(w, "Website unavailable.", http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, req)
	})
}

func (s *Service) websiteHost(req *http.Request) bool {
	access := s.website.access.Load()
	if access == nil || req.Header.Get("X-Forwarded-Proto") != "http" {
		return true
	}
	host, port, err := net.SplitHostPort(req.Header.Get("X-Forwarded-Host"))
	if err != nil || !loopbackHost(host) {
		return true
	}
	return port == strconv.FormatUint(uint64(access.EffectivePort), 10)
}
