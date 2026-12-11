// Package acpregistry embeds the upstream catalogue selected for this Studio release.
package acpregistry

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
)

//go:embed registry.json
var snapshot string

func Snapshot() string { return snapshot }

func Digest() string {
	return digest
}

var digest = func() string {
	sum := sha256.Sum256([]byte(snapshot))
	return hex.EncodeToString(sum[:])
}()
