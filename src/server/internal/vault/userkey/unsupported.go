//go:build !windows && !darwin && !linux

package userkey

import (
	"context"
	"errors"
)

var errUnsupported = errors.New("this system does not support local server key protection")

func load(context.Context, string, string) ([]byte, error) {
	return nil, errUnsupported
}

func save(context.Context, string, string, []byte) error {
	return errUnsupported
}
