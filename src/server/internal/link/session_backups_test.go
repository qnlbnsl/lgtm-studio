package link

import (
	"bytes"
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

type backupTestKeys map[string][]byte

func (k backupTestKeys) ReadSecret(_ context.Context, name string) ([]byte, bool, error) {
	b, ok := k[name]
	return bytes.Clone(b), ok, nil
}
func (k backupTestKeys) WriteSecret(_ context.Context, name string, data []byte) error {
	k[name] = bytes.Clone(data)
	return nil
}
func TestNativeBackupKeyAndSnapshotBinding(t *testing.T) {
	ctx := t.Context()
	s := &Service{backupKeys: backupTestKeys{}}
	first, err := s.sessionCipher(ctx, "first", true)
	if err != nil {
		t.Fatal(err)
	}
	record := first.Seal(nil, nil, []byte("session"), []byte("snapshot"))
	same, err := s.sessionCipher(ctx, "first", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := same.Open(nil, nil, record, []byte("snapshot")); err != nil {
		t.Fatal(err)
	}
	if _, err := same.Open(nil, nil, record, []byte("unrelated")); err == nil {
		t.Fatal("snapshot substitution accepted")
	}
	if _, err := s.sessionCipher(ctx, "other", false); err == nil {
		t.Fatal("missing key recreated on read")
	}
	other, err := s.sessionCipher(ctx, "other", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Open(nil, nil, record, []byte("snapshot")); err == nil {
		t.Fatal("another agent decrypted session")
	}
}

func TestNativeBackupDispatch(t *testing.T) {
	id := "0190a000-0000-7000-8000-0000000000b2"
	session := "f2ce4811-e5f0-495a-9cad-a9abaf64124b"
	start := &linkv1.StartAgent{AgentId: id, Harness: "claude", ResolvedPath: "/checkout", PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, Goal: "Continue", OpeningTurn: 1, SignInId: &id, ResumeSessionId: &session, RestoreSessionBackup: true}
	cmd := &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}}
	_, queued, err := agentCommandAction(cmd)
	if err != nil || !queued.GetStartAgent().GetRestoreSessionBackup() || queued.GetStartAgent().GetResumeSessionId() != session {
		t.Fatalf("restore lost on dispatch: %v", err)
	}
	start.SignInId = nil
	if _, _, err := agentCommandAction(cmd); err == nil {
		t.Fatal("dispatched restore without an account")
	}
}
