package usage

import (
	"context"
	"errors"
	"strconv"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

var errUsageWatchStopping = errors.New("The server is stopping.")

// WatchAccountUsage sends every account row, then each committed change. The rows carry the times
// of their readings, so the website expires measured warnings on its own clock.
func (s *Service) WatchAccountUsage(ctx context.Context, _ *connect.Request[webv1.WatchAccountUsageRequest], stream *connect.ServerStream[webv1.WatchAccountUsageResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)

	verifier, ok := api.SessionVerifier(ctx)
	if !ok {
		return usageWatchError(watch.ErrWatchUnauthorized, false)
	}
	if s.watchShutdown != nil {
		if s.watchShutdown.Err() != nil {
			return usageWatchError(errUsageWatchStopping, false)
		}
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(s.watchShutdown, func() { cancel(errUsageWatchStopping) })
		defer stop()
	}
	if s.follower == nil {
		return usageWatchError(store.ErrFeedUnavailable, false)
	}
	source := watch.Source[*webv1.AccountUsage]{
		Topic: accountTopic, RefreshKey: accountRefreshKey,
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := s.sessions.CheckInRead(ctx, tx, verifier)
			if errors.Is(err, auth.ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		},
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*webv1.AccountUsage, error) {
			accounts, err := readAccounts(ctx, tx, "")
			if err != nil {
				return nil, err
			}
			records := make([]*webv1.AccountUsage, 0, len(accounts))
			for _, account := range accounts {
				records = append(records, publicAccount(account))
			}
			return records, nil
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*webv1.AccountUsage, bool, error) {
			accounts, err := readAccounts(ctx, tx, "WHERE a.id = $1", id)
			if err != nil || len(accounts) == 0 {
				return nil, false, err
			}
			return publicAccount(accounts[0]), true, nil
		},
	}
	sentSnapshot := false
	err := watch.Serve(ctx, s.store, s.follower, source, func(ctx context.Context, message watch.Message[*webv1.AccountUsage]) error {
		response := &webv1.WatchAccountUsageResponse{Position: &webv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			response.Change = &webv1.WatchAccountUsageResponse_All{All: &webv1.AccountUsageList{Accounts: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &webv1.WatchAccountUsageResponse_Saved{Saved: *message.Saved}
		default:
			response.Change = &webv1.WatchAccountUsageResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		err := transport.Send(ctx, func() error { return stream.Send(response) })
		if err == nil && message.Snapshot != nil {
			sentSnapshot = true
		}
		return err
	})
	return usageWatchError(err, sentSnapshot)
}

// publicAccount projects a stored account for the website. A denial that the server recorded shows
// as a provider that does not allow ordinary usage.
func publicAccount(account Account) *webv1.AccountUsage {
	record := &webv1.AccountUsage{
		Id: account.ID, AccountId: account.AccountID, ClientId: account.MachineID, Harness: account.Harness,
		SignedIn: account.SignedIn, ObservedAt: timestamp(account.ObservedAt),
		OrdinaryUsageAllowed: account.OrdinaryUsageAllowed,
		ObservationRevision:  strconv.FormatInt(account.ObservationRevision, 10),
	}
	if signInID, ok := signInOfSlot(account.ID); ok {
		// The row of a sign-in of the server belongs to no machine. The website labels it with the
		// sign-in's name. Stage 2, part 6.
		record.SignInId, record.ClientId = &signInID, ""
	}
	if account.Denied {
		denied := false
		record.OrdinaryUsageAllowed = &denied
	}
	for _, limit := range account.Limits {
		public := &webv1.AccountUsageLimit{
			Key: limit.Key, WindowMinutes: limit.WindowMinutes, UsedBasisPoints: limit.UsedBasisPoints,
			ObservedAt: timestamppb.New(limit.ObservedAt), ResetsAt: timestamp(limit.ResetsAt),
			Signal: publicSignal(limit.Signal),
		}
		if limit.ModelID != "" {
			model := limit.ModelID
			public.ModelId = &model
		}
		record.Limits = append(record.Limits, public)
	}
	return record
}

func publicSignal(signal linkv1.LimitSignal) webv1.AccountLimitSignal {
	switch signal {
	case linkv1.LimitSignal_LIMIT_SIGNAL_ALLOWED:
		return webv1.AccountLimitSignal_ACCOUNT_LIMIT_SIGNAL_ALLOWED
	case linkv1.LimitSignal_LIMIT_SIGNAL_WARNING:
		return webv1.AccountLimitSignal_ACCOUNT_LIMIT_SIGNAL_WARNING
	case linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED:
		return webv1.AccountLimitSignal_ACCOUNT_LIMIT_SIGNAL_REJECTED
	default:
		return webv1.AccountLimitSignal_ACCOUNT_LIMIT_SIGNAL_UNSPECIFIED
	}
}

func timestamp(value *time.Time) *timestamppb.Timestamp {
	if value == nil {
		return nil
	}
	return timestamppb.New(*value)
}

func usageWatchError(err error, sentSnapshot bool) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, watch.ErrWatchUnauthorized):
		if !sentSnapshot {
			return connect.NewError(connect.CodeUnauthenticated, errors.New("Sign in to continue."))
		}
		return connect.NewError(connect.CodeUnauthenticated, watch.ErrWatchUnauthorized)
	case errors.Is(err, watch.ErrAuthorizationUnavailable):
		return connect.NewError(connect.CodeUnavailable, watch.ErrAuthorizationUnavailable)
	case errors.Is(err, store.ErrWatchLagged):
		return connect.NewError(connect.CodeAborted, store.ErrWatchLagged)
	case errors.Is(err, store.ErrFeedUnavailable):
		return connect.NewError(connect.CodeUnavailable, store.ErrFeedUnavailable)
	case errors.Is(err, errUsageWatchStopping):
		return connect.NewError(connect.CodeUnavailable, errUsageWatchStopping)
	default:
		return usageReadError(err)
	}
}
