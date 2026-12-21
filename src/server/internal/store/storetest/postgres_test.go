package storetest

import "testing"

// Issue 1645: a test database that does not fit under the server's connection limit is refused
// with a plain sentence.
func TestRoomForRefusesATestDatabaseThatDoesNotFit(t *testing.T) {
	t.Parallel()
	if err := roomFor(100, 91, 9); err != nil {
		t.Errorf("Nine free connections for a need of nine were refused: %v", err)
	}
	err := roomFor(100, 92, 9)
	if err == nil {
		t.Fatal("Eight free connections for a need of nine were accepted.")
	}
	if want := "The PostgreSQL fixture server has 8 free connections, and a test database needs 9."; err.Error() != want {
		t.Errorf("The refusal says %q, want %q.", err.Error(), want)
	}
}
