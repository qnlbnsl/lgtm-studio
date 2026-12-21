package link

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	firstRunOperation = "01890a5d-ac96-774b-bcce-b302099a8057"
	firstRunCommand   = "01890a5d-ac96-774b-bcce-b302099a8058"
)

// openSSHKey returns the public half of an Ed25519 key in the OpenSSH form.
func openSSHKey(t *testing.T) string {
	t.Helper()
	public, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	var blob []byte
	for _, part := range [][]byte{[]byte("ssh-ed25519"), public} {
		blob = binary.BigEndian.AppendUint32(blob, uint32(len(part)))
		blob = append(blob, part...)
	}
	return "ssh-ed25519 " + base64.StdEncoding.EncodeToString(blob)
}

// TestFirstRunCommands checks that the commands of the guided first run keep only their declared
// fields and refuse a path that is neither absolute nor at the home.
func TestFirstRunCommands(t *testing.T) {
	t.Parallel()
	kind, clean, err := commandAction(&linkv1.Command{Action: &linkv1.Command_ScanFolder{ScanFolder: &linkv1.ScanFolder{
		OperationId: firstRunOperation, Path: "~/projects"}}})
	if err != nil || kind != string(CommandScanFolder) || clean.GetScanFolder().GetPath() != "~/projects" {
		t.Fatalf("A valid scan must be kept, got %q and %v.", kind, err)
	}
	if _, _, err := commandAction(&linkv1.Command{Action: &linkv1.Command_ScanFolder{ScanFolder: &linkv1.ScanFolder{
		OperationId: firstRunOperation, Path: "projects"}}}); err == nil {
		t.Error("A relative scan path must be refused.")
	}
	if kind, _, err := commandAction(&linkv1.Command{Action: &linkv1.Command_ListChildren{ListChildren: &linkv1.ListChildren{
		OperationId: firstRunOperation, Path: "/srv"}}}); err != nil || kind != string(CommandListChildren) {
		t.Error("A valid list must be kept.")
	}
	if kind, _, err := commandAction(&linkv1.Command{Action: &linkv1.Command_MakeSigningKey{MakeSigningKey: &linkv1.MakeSigningKey{}}}); err != nil || kind != string(CommandMakeSigningKey) {
		t.Error("MakeSigningKey must be kept.")
	}
}

// TestCloneIntoParent checks the clone command's parent folder and the identity's signing flag.
func TestCloneIntoParent(t *testing.T) {
	t.Parallel()
	parent := "~/code"
	clone := cleanCloneRepository(&linkv1.CloneRepository{OperationId: firstRunOperation, CloneLink: "https://github.com/octo/alpha.git",
		Name: "renamed", ParentFolder: &parent})
	if clone == nil || clone.GetParentFolder() != parent || clone.GetExpectedRoot() != "" {
		t.Fatal("A clone into a parent folder must keep the folder.")
	}
	for _, bad := range []string{"code", "~/code/", "/srv/../etc", "~//abs"} {
		if cleanCloneRepository(&linkv1.CloneRepository{OperationId: firstRunOperation, CloneLink: "https://github.com/octo/alpha.git",
			Name: "renamed", ParentFolder: &bad}) != nil {
			t.Errorf("The parent folder %q must be refused.", bad)
		}
	}
	if cleanCloneRepository(&linkv1.CloneRepository{OperationId: firstRunOperation, CloneLink: "https://github.com/octo/alpha.git",
		Name: "renamed", ParentFolder: &parent, ExpectedRoot: "/srv"}) != nil {
		t.Error("A clone with a parent folder must not also carry a root.")
	}
	if !validRepositoryCloned(&linkv1.RepositoryCloned{OperationId: firstRunOperation, CommandId: firstRunCommand,
		Result: &linkv1.RepositoryCloned_Refusal{Refusal: linkv1.CloneRefusal_CLONE_REFUSAL_PARENT_NOT_WRITABLE}}) {
		t.Error("The refusals of a parent folder must be valid.")
	}
	if !copyGitIdentity(&linkv1.GitIdentity{Name: "Octo", Email: "octo@example.test", Sign: true}).GetSign() {
		t.Error("The copy of an identity must keep its signing flag.")
	}
}

// TestFirstRunReports checks the shapes of the paged reports and of the signing key.
func TestFirstRunReports(t *testing.T) {
	t.Parallel()
	scanned := func(report *linkv1.FolderScanned) ReportKind {
		return firstRunReportKind(&linkv1.Event{Report: &linkv1.Event_FolderScanned{FolderScanned: report}})
	}
	valid := &linkv1.FolderScanned{OperationId: firstRunOperation, CommandId: firstRunCommand, Page: 1, Pages: 2,
		ResolvedPath: "/home/u/projects", WorktreesLeftOut: 126, Repositories: []*linkv1.ScannedRepository{{Path: "/home/u/projects/alpha", Name: "alpha"}}}
	if scanned(valid) != ReportFolderScanned {
		t.Fatal("A valid page of a scan must be routed.")
	}
	for _, bad := range []*linkv1.FolderScanned{
		{OperationId: firstRunOperation, CommandId: firstRunCommand, Page: 2, Pages: 2, ResolvedPath: "/p"},
		{OperationId: firstRunOperation, CommandId: firstRunCommand, Pages: 1, ResolvedPath: "relative"},
		{OperationId: firstRunOperation, CommandId: firstRunCommand, Pages: 1, ResolvedPath: "/p",
			Repositories: []*linkv1.ScannedRepository{{Path: "/p/a", Name: "b"}}},
		{OperationId: firstRunOperation, CommandId: firstRunCommand, Pages: 2, Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_READABLE},
		{OperationId: firstRunOperation, CommandId: firstRunCommand, Pages: 1, Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_A_GIT_REPOSITORY},
		{OperationId: firstRunOperation, CommandId: firstRunCommand, Pages: 1, Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_READABLE,
			WorktreesLeftOut: 2},
	} {
		if scanned(bad) != "" {
			t.Errorf("The page %v must be refused.", bad)
		}
	}
	listed := firstRunReportKind(&linkv1.Event{Report: &linkv1.Event_ChildrenListed{ChildrenListed: &linkv1.ChildrenListed{
		OperationId: firstRunOperation, CommandId: firstRunCommand, Pages: 1, ResolvedPath: "/p",
		Folders: []*linkv1.ChildFolder{{Name: ".hidden"}, {Name: "a/b"}}}}})
	if listed != "" {
		t.Error("A child folder with a slash must be refused.")
	}

	key := openSSHKey(t)
	made := func(result *linkv1.SigningKeyMade) ReportKind {
		result.CommandId = firstRunCommand
		return firstRunReportKind(&linkv1.Event{Report: &linkv1.Event_SigningKeyMade{SigningKeyMade: result}})
	}
	if made(&linkv1.SigningKeyMade{Result: &linkv1.SigningKeyMade_PublicKey{PublicKey: key}}) != ReportSigningKeyMade {
		t.Fatal("A valid signing key must be routed.")
	}
	for _, bad := range []string{key + " comment", "ssh-rsa " + strings.TrimPrefix(key, "ssh-ed25519 "), "ssh-ed25519 !!!", "ssh-ed25519 "} {
		if made(&linkv1.SigningKeyMade{Result: &linkv1.SigningKeyMade_PublicKey{PublicKey: bad}}) != "" {
			t.Errorf("The key %q must be refused.", bad)
		}
	}
	if made(&linkv1.SigningKeyMade{Result: &linkv1.SigningKeyMade_Refusal{Refusal: linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_FAILED}}) != ReportSigningKeyMade {
		t.Error("A known refusal must be routed.")
	}
}
