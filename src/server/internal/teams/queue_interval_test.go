package teams

import (
	"testing"
	"time"
)

func TestQueueInterval(t *testing.T) {
	t.Parallel()
	if queueInterval != 3*time.Second {
		t.Fatalf("Default queue interval = %v", queueInterval)
	}
}
