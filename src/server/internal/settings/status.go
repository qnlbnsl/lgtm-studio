package settings

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	// Licence is the licence of LGTM Studio, as the mock's About page shows it.
	Licence = "Apache License 2.0"
	// updateCheckLimit bounds the update check.
	updateCheckLimit = 10 * time.Second
	// statusProbeLimit bounds the probes of the database and the vault.
	statusProbeLimit = 3 * time.Second
	// maxReleaseBytes bounds the release document that the update check reads.
	maxReleaseBytes = 64 << 10
	maxVersionBytes = 64
)

// homeFolder matches the home folder of a person on Linux or macOS at the start of a path.
var homeFolder = regexp.MustCompile(`^/(?:home|Users)/[^/]+(?:/|$)`)

// shortFolder shortens a folder under a home folder to start with "~", as the mock shows the data
// folder.
func shortFolder(folder string) string {
	if prefix := homeFolder.FindString(folder); prefix != "" {
		rest := strings.TrimPrefix(folder, strings.TrimSuffix(prefix, "/"))
		return "~" + rest
	}
	return folder
}

// GetServerStatus reads the version, the contract revision, the start time, whether the database
// answers, the state of the vault, the machines, the data folder and the licence.
func (s *Service) GetServerStatus(ctx context.Context, _ *connect.Request[lgtmv1.GetServerStatusRequest]) (*connect.Response[lgtmv1.GetServerStatusResponse], error) {
	status := &lgtmv1.GetServerStatusResponse{
		LocalStorage: s.options.LocalStorage,
		Version:      api.Version,
		Contract:     api.ContractRevision,
		DataFolder:   shortFolder(s.options.DataFolder),
		Licence:      Licence,
		Vault:        lgtmv1.VaultState_VAULT_STATE_UNREACHABLE,
	}
	if !s.options.StartedAt.IsZero() {
		status.StartedAt = timestamppb.New(s.options.StartedAt)
	}
	probe, cancel := context.WithTimeout(ctx, statusProbeLimit)
	defer cancel()
	var machineIDs []string
	err := s.store.Read(probe, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, "SELECT id FROM machines ORDER BY id")
		if err != nil {
			return err
		}
		machineIDs, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	status.DatabaseOk = err == nil
	status.Machines = uint32(len(machineIDs))
	if s.options.Online != nil {
		for _, id := range machineIDs {
			if s.options.Online(id) {
				status.MachinesOnline++
			}
		}
	}
	if s.options.Vault != nil {
		vault, cancel := context.WithTimeout(ctx, statusProbeLimit)
		status.Vault = s.options.Vault(vault)
		cancel()
	}
	return connect.NewResponse(status), nil
}

// CheckForUpdate reads the version of the newest release from LGTM_RELEASE_URL and compares it
// with this server's version. It waits at most 10 seconds.
func (s *Service) CheckForUpdate(ctx context.Context, _ *connect.Request[lgtmv1.CheckForUpdateRequest]) (*connect.Response[lgtmv1.CheckForUpdateResponse], error) {
	if s.options.ReleaseURL == "" {
		return connect.NewResponse(&lgtmv1.CheckForUpdateResponse{Result: lgtmv1.UpdateCheck_UPDATE_CHECK_NO_SOURCE}), nil
	}
	newest, ok := s.readRelease(ctx)
	if !ok {
		return connect.NewResponse(&lgtmv1.CheckForUpdateResponse{Result: lgtmv1.UpdateCheck_UPDATE_CHECK_UNREADABLE}), nil
	}
	result := lgtmv1.UpdateCheck_UPDATE_CHECK_UP_TO_DATE
	if compareVersions(newest, api.Version) > 0 {
		result = lgtmv1.UpdateCheck_UPDATE_CHECK_NEWER
	}
	return connect.NewResponse(&lgtmv1.CheckForUpdateResponse{Result: result, NewestVersion: newest}), nil
}

// readRelease reads the field version of the release document.
func (s *Service) readRelease(ctx context.Context) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, updateCheckLimit)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.options.ReleaseURL, nil)
	if err != nil {
		return "", false
	}
	request.Header.Set("Accept", "application/json")
	response, err := s.options.HTTP.Do(request)
	if err != nil {
		return "", false
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", false
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxReleaseBytes+1))
	if err != nil || len(body) > maxReleaseBytes {
		return "", false
	}
	var release struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(body, &release) != nil || !validWord(release.Version, maxVersionBytes) {
		return "", false
	}
	return release.Version, true
}

// compareVersions compares two versions of the form [v]1.2.3, part by part, numbers as numbers.
// A part that is not a number compares as text. A version with a suffix after "-" is older than
// the same version without one.
func compareVersions(a, b string) int {
	a, b = strings.TrimPrefix(a, "v"), strings.TrimPrefix(b, "v")
	aCore, aPre, _ := strings.Cut(a, "-")
	bCore, bPre, _ := strings.Cut(b, "-")
	aParts, bParts := strings.Split(aCore, "."), strings.Split(bCore, ".")
	for i := range max(len(aParts), len(bParts)) {
		x, y := "0", "0"
		if i < len(aParts) {
			x = aParts[i]
		}
		if i < len(bParts) {
			y = bParts[i]
		}
		if c := comparePart(x, y); c != 0 {
			return c
		}
	}
	switch {
	case aPre == bPre:
		return 0
	case aPre == "":
		return 1
	case bPre == "":
		return -1
	}
	return strings.Compare(aPre, bPre)
}

func comparePart(x, y string) int {
	xn, xErr := strconv.ParseUint(x, 10, 64)
	yn, yErr := strconv.ParseUint(y, 10, 64)
	if xErr == nil && yErr == nil {
		switch {
		case xn < yn:
			return -1
		case xn > yn:
			return 1
		}
		return 0
	}
	return strings.Compare(x, y)
}
