// Package clientupdate defines the signed authorization for a managed client update.
package clientupdate

import "encoding/binary"

func ValidArtifact(name string) bool {
	switch name {
	case "lgtm-client-darwin-arm64", "lgtm-client-linux-amd64", "lgtm-client-linux-arm64":
		return true
	}
	return false
}

func Message(machine string, clientNonce, serverNonce []byte, artifact string, current, desired []byte) []byte {
	message := []byte("LGTM client update v1\x00")
	for _, field := range [][]byte{[]byte(machine), clientNonce, serverNonce, []byte(artifact), current, desired} {
		message = binary.BigEndian.AppendUint32(message, uint32(len(field)))
		message = append(message, field...)
	}
	return message
}
