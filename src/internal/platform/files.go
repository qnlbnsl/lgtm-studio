// Package platform implements local file protection and locking for Studio.
package platform

import "errors"

var ErrLocked = errors.New("the file is already locked")
