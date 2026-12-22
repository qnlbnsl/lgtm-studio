package projects_test

import (
	"path"
	"testing"

	"connectrpc.com/connect"
)

// TestMakeRefusesAnAttachedDestination holds the review of issue 2033: Make never takes a path
// where the server holds an attached folder. A committed checkout attached at the destination, which
// the owner then moved away, refuses Make at its start with the sentence of a name that exists, and
// no operation or command is stored. A creation that began before the owner attached its new folder
// still reports into that folder, which the same test covers in TestRepositoryMadeSharesAttachment.
func TestMakeRefusesAnAttachedDestination(t *testing.T) {
	t.Parallel()
	f := newRepositoryMadeFixture(t)
	const name = "moved-away"
	destination := path.Join(madeRoot, name)
	applyRepositoryAdd(t, f.reportFixture, f.machine, f.streamID, &f.mark, nil, destination,
		repositoryOrigin{first: new("old-history")})
	before := readRepositoryCounts(t, f.reportFixture)
	operations := repositoryObserve[int64](t, f.reportFixture, "SELECT count(*) FROM folder_operations WHERE kind = 'create'")

	call := createRepositoryCall{key: projectMigrationID(t), machine: f.machine, name: name}
	requireOperationRefusal(t, call.run(t.Context(), f.creationService, call.key), connect.CodeAlreadyExists,
		"That repository name already exists on the machine.")
	if got := repositoryObserve[int64](t, f.reportFixture, "SELECT count(*) FROM folder_operations WHERE kind = 'create'"); got != operations {
		t.Fatalf("The refused Make stored %d creation operations, want %d.", got, operations)
	}
	if repositoryObserve[bool](t, f.reportFixture, "SELECT EXISTS (SELECT FROM link_commands WHERE action = 'make_repository')") {
		t.Fatal("The refused Make queued a command for the machine.")
	}
	requireRepositoryCounts(t, f.reportFixture, before.repositories, before.folders)

	// Another name under the same root is made as before.
	op := f.admitCreationNamed(t, "fresh")
	f.applyMade(t, op.evidence())
	f.requireCreationReply(t, op)
}
