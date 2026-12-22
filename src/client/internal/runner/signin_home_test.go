package runner

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestSignInHomesKeepFiveAccountsIndependent(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	var writers sync.WaitGroup
	for i := range 5 {
		writers.Go(func() {
			id := fmt.Sprintf("00000000-0000-0000-0000-%012d", i)
			home, err := signInHome(state, "example-acp", id)
			if err == nil {
				err = os.WriteFile(filepath.Join(home, "account"), []byte(id), 0o600)
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
	writers.Wait()
	for i := range 5 {
		id := fmt.Sprintf("00000000-0000-0000-0000-%012d", i)
		home, err := signInHome(state, "example-acp", id)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(home, "account"))
		if err != nil || string(data) != id {
			t.Fatal("account did not survive reopening its home", err)
		}
		other, err := signInHome(state, "another-acp", id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(other, "account")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("a second harness could see the first harness account", err)
		}
	}
}

func TestSignInHomeRejectsRedirectedDirectory(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	const id = "00000000-0000-0000-0000-000000000001"
	other := t.TempDir()
	if err := os.Symlink(other, filepath.Join(state, "sign-ins")); err != nil {
		t.Fatal(err)
	}
	if _, err := signInHome(state, "example-acp", id); err == nil {
		t.Fatal("accepted a symlink")
	}
	entries, err := os.ReadDir(other)
	if err != nil || len(entries) != 0 {
		t.Fatal("created an account outside the state directory", err)
	}
}
