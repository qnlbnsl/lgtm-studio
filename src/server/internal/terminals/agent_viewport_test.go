package terminals

import "testing"

func TestAgentPageStartsAtItsViewportDraw(t *testing.T) {
	t.Parallel()
	id := "agent"
	term := &live{agentID: &id, synced: true, ring: []byte("staleCURRENTlive"), wake: make(chan struct{}),
		viewport: agentViewport{requested: 2, opened: 2, from: 5, end: 12}}
	page := &attachment{t: term, viewport: 2}
	attached, err := page.next(t.Context())
	if err != nil || attached.GetAttached().GetOldestOffset() != 5 {
		t.Fatalf("page attached before its draw: %v, %v", attached, err)
	}
	output, err := page.next(t.Context())
	if err != nil || string(output.GetOutput().GetData()) != "CURRENTlive" {
		t.Fatalf("page began with %v, %v", output, err)
	}
}
