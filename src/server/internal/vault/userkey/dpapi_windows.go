package userkey

import (
	"bytes"
	"context"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

var errWindowsKey = errors.New("cannot access the protected local server key. Sign in with the original Windows account and retry")

func save(_ context.Context, dir, id string, key []byte) error {
	sealed, err := dpapi(id, key, true)
	if err != nil {
		return err
	}
	return writeBlob(dir, id, sealed)
}

func load(_ context.Context, dir, id string) ([]byte, error) {
	sealed, err := readBlob(dir, id)
	if err != nil {
		return nil, err
	}
	key, err := dpapi(id, sealed, false)
	if err != nil || len(key) != keySize {
		clear(key)
		// Windows cannot distinguish a different account from bad ciphertext.
		return nil, errWindowsKey
	}
	return key, nil
}

func dpapi(id string, data []byte, protect bool) ([]byte, error) {
	// Bind the blob to this installation as well as the current Windows
	// user. Never set CRYPTPROTECT_LOCAL_MACHINE.
	scope := []byte(service + "/" + id)
	entropy := windows.DataBlob{Size: uint32(len(scope)), Data: &scope[0]}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&in, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil || out.Data == nil {
		return nil, errWindowsKey
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	result := unsafe.Slice(out.Data, out.Size)
	defer clear(result)
	return bytes.Clone(result), nil
}
