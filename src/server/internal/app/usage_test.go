package app

import (
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestUsageAppRegistration checks that the assembled server migrates, registers and mounts the
// Usage part of stage 1: discovery lists it, the account watch sends its snapshot, and a usage
// read answers.
func TestUsageAppRegistration(t *testing.T) {
	t.Parallel()
	f := startProjectApp(t)
	discovery, err := f.session.GetServer(t.Context(), connect.NewRequest(&webv1.GetServerRequest{}))
	if err != nil || !slices.Contains(discovery.Msg.GetServices(), lgtmv1connect.UsageServiceName) {
		t.Fatalf("The assembled application did not advertise the Usage service: %v.", err)
	}
	if !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (SELECT FROM schema_migrations WHERE part = 'usage' AND version >= 1)`) {
		t.Error("Startup did not apply the Usage manifest.")
	}

	client := lgtmv1connect.NewUsageServiceClient(f.http, f.cfg.PublicURL)
	stream, err := client.WatchAccountUsage(t.Context(), connect.NewRequest(&webv1.WatchAccountUsageRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Receive() || stream.Msg().GetAll() == nil {
		t.Fatalf("The account watch sent no snapshot: %v.", stream.Err())
	}
	read, err := client.GetUsage(t.Context(), connect.NewRequest(&webv1.GetUsageRequest{
		From: timestamppb.New(time.Now().Add(-time.Hour)), Until: timestamppb.New(time.Now()),
		GroupBy: webv1.UsageDimension_USAGE_DIMENSION_PROJECT,
	}))
	if err != nil || read.Msg.GetPeriodTotal().GetTokens() != 0 || len(read.Msg.GetGroups()) != 0 {
		t.Errorf("An empty ledger read %v with %v.", read, err)
	}
}
