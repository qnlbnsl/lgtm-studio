package projects

import (
	"testing"
	"time"
)

func TestDefaultFolderWait(t *testing.T) {
	t.Parallel()
	service := NewService(nil, nil, nil, nil, nil, t.Context())
	if got := service.limits.FolderWait; got != 25*time.Second {
		t.Fatalf("Default folder wait = %v", got)
	}
}
