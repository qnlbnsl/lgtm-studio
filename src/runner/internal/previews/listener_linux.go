package previews

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
)

var errInspect = errors.New("The runner could not verify the local listening socket.")

// Linux prints each address as native-endian 32-bit words. A wildcard
// socket is reached only through the loopback of its own address family.
func loopbackAddress(raw string) string {
	ip, err := hex.DecodeString(raw)
	if err != nil || len(ip) != net.IPv4len && len(ip) != net.IPv6len {
		return ""
	}
	for offset := 0; offset < len(ip); offset += 4 {
		word := ip[offset : offset+4]
		binary.BigEndian.PutUint32(word, binary.NativeEndian.Uint32(word))
	}
	addr := net.IP(ip)
	if addr.IsLoopback() {
		return addr.String()
	}
	if addr.IsUnspecified() {
		if len(ip) == net.IPv4len {
			return net.IPv4(127, 0, 0, 1).String()
		}
		return net.IPv6loopback.String()
	}
	return ""
}

// Register only an unambiguous listener of the runner account. The grant
// includes the original binding, kernel socket inode and boot identifier.
func localListener(port uint32) (listener, error) {
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil || len(boot) == 0 {
		return listener{}, errInspect
	}
	var found listener
	reason := errors.New("No application is listening on this port.")
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		file, err := os.Open(table)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return listener{}, errInspect
		}
		defer file.Close()
		rows := bufio.NewScanner(file)
		for rows.Scan() {
			row := strings.Fields(rows.Text())
			if len(row) < 10 || row[3] != "0A" {
				continue
			}
			raw, number, _ := strings.Cut(row[1], ":")
			n, err := strconv.ParseUint(number, 16, 16)
			if err != nil || uint32(n) != port {
				continue
			}
			host := loopbackAddress(raw)
			if host == "" {
				reason = errors.New("The site does not accept loopback connections.")
				continue
			}
			if row[7] != strconv.Itoa(os.Geteuid()) {
				return listener{}, errors.New("The site belongs to another account.")
			}
			if row[9] == "0" {
				return listener{}, errInspect
			}
			if found.id != "" {
				return listener{}, errors.New("More than one local listener uses this port.")
			}
			found = listener{host: host, id: strconv.Itoa(int(port)) + " " + string(boot) + row[1] + " " + row[9]}
		}
		if rows.Err() != nil {
			return listener{}, errInspect
		}
	}
	if found.id == "" {
		return listener{}, reason
	}
	return found, nil
}
