// Package runnerupdate defines the signed authorization for a managed runner update.
package runnerupdate

import "encoding/binary"

func ValidArtifact(name string) bool {
	switch name {
	case "lgtm-runner-darwin-arm64", "lgtm-runner-linux-amd64", "lgtm-runner-linux-arm64":
		return true
	}
	return false
}

func Message(machine string, runnerNonce, serverNonce []byte, artifact string, current, desired []byte) []byte {
	message := []byte("LGTM runner update v1\x00")
	for _, field := range [][]byte{[]byte(machine), runnerNonce, serverNonce, []byte(artifact), current, desired} {
		message = binary.BigEndian.AppendUint32(message, uint32(len(field)))
		message = append(message, field...)
	}
	return message
}
