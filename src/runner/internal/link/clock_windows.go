package link

import (
	"time"

	"golang.org/x/sys/windows"
)

func elapsedClock() (time.Duration, error) { return windows.DurationSinceBoot(), nil }
