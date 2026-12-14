package connections

import (
	"context"
	"errors"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// RunLocalChecks keeps GitHub network work outside the machine transaction.
// A single buffered wakeup coalesces overlapping desktop requests.
func (s *Service) RunLocalChecks(ctx context.Context, requests <-chan struct{}) {
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-requests:
			if !ok {
				return
			}
			pass, cancel := context.WithTimeout(ctx, time.Minute)
			s.checkLocalGitHub(pass)
			cancel()
		}
	}
}

func (s *Service) checkLocalGitHub(ctx context.Context) {
	// This also renews an expiring user token and updates the installations.
	if err := s.refreshSignIn(ctx); err != nil {
		s.log("The desktop could not check the GitHub sign-in.")
	}
	accounts, _, err := s.accounts(ctx, "", false)
	if err != nil {
		s.log("The desktop could not list its GitHub accounts.")
		return
	}
	for _, account := range accounts {
		if ctx.Err() != nil {
			return
		}
		if account.via == "sign_in" {
			continue
		}
		// Check one page with the same credentials and refusal handling used
		// by the repository picker. Do not clone, fetch, or change a remote.
		check, cancel := context.WithTimeout(ctx, 12*time.Second)
		_, _, err := s.page(check, account, 1)
		cancel()
		if err == nil && account.refused && account.via == "app" {
			err = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, `UPDATE github_accounts SET refused=false
    WHERE login_key=$1 AND via='app' AND connected_at=$2`, account.key, account.connectedAt)
				return err
			})
		}
		if err != nil && !errors.Is(err, errRefused) {
			s.log("The desktop could not verify a GitHub connection.")
		}
	}
}
