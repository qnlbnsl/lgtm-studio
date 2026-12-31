package previews

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

var errInspect = errors.New("The runner could not verify the local listening socket.")

// Linux prints each address as native-endian 32-bit words. Use the loopback
// of the original address family first for wildcard sockets.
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
	all, err := localListeners(port)
	if err != nil {
		return listener{}, err
	}
	if len(all) != 1 {
		return listener{}, errors.New("More than one local listener uses this port.")
	}
	if all[0].id == "" {
		return listener{}, errors.New("The site belongs to another account.")
	}
	return all[0], nil
}

func localListeners(port uint32) ([]listener, error) {
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil || len(boot) == 0 {
		return nil, errInspect
	}
	var found []listener
	reason := errors.New("No application is listening on this port.")
	for _, table := range []string{"/proc/net/tcp6", "/proc/net/tcp"} {
		file, err := os.Open(table)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, errInspect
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
				// Preserve the address as occupied, without granting it.
				found = append(found, listener{host: host})
				continue
			}
			if row[9] == "0" {
				return nil, errInspect
			}
			found = append(found, listener{host: host, wildcard6: raw == "00000000000000000000000000000000", socket: "socket:[" + row[9] + "]", id: strconv.Itoa(int(port)) + " " + string(boot) + row[1] + " " + row[9]})
		}
		if rows.Err() != nil {
			return nil, errInspect
		}
	}
	if len(found) == 0 {
		return nil, reason
	}
	return found, nil
}

// A port can be claimed by another application between closing the
// reservation and the product binding it. Check the listener's process
// tree before probing, then pin that listener for all subsequent dials.
func (p *preview) probe(ctx context.Context) *endpoint {
	if !p.importPort {
		return probe(ctx, p.port)
	}
	sites, err := localListeners(p.port)
	if err != nil {
		return nil
	}
	// Check IPv4 last during discovery, then try it first. A different
	// address on the same port cannot receive this connection.
	for _, site := range slices.Backward(sites) {
		if site.id == "" || !canDialImport(sites, site, site.host) || !p.ownsListener(site) {
			continue
		}
		hosts := []string{site.host}
		if site.wildcard6 {
			// A dual-stack wildcard socket may still serve IPv4 on a
			// machine without IPv6 loopback.
			hosts = append(hosts, "127.0.0.1")
		}
		for _, host := range hosts {
			if host != site.host && !canDialImport(sites, site, host) {
				continue
			}
			ep := probeSite(ctx, host, p.port, func() bool {
				current, err := localListeners(p.port)
				return err == nil && canDialImport(current, site, host)
			})
			if ep != nil {
				return ep
			}
		}
	}
	return nil
}

// A fallback must still match the original socket on each dial. A
// separate IPv4 binding, even from the same account, rules it out.
func canDialImport(sites []listener, site listener, host string) bool {
	if host != site.host && (!site.wildcard6 || host != "127.0.0.1") {
		return false
	}
	found := false
	for _, candidate := range sites {
		if host != site.host && candidate.host == host {
			return false
		}
		if candidate.host == site.host {
			if found || candidate != site {
				return false
			}
			found = true
		}
	}
	return found
}

func (p *preview) ownsListener(site listener) bool {
	return walkPreviewTree(p.group, func(pid int, _ uint64) bool {
		dir := "/proc/" + strconv.Itoa(pid) + "/fd"
		fds, _ := os.ReadDir(dir)
		for _, fd := range fds {
			target, err := os.Readlink(dir + "/" + fd.Name())
			if err == nil && target == site.socket {
				if group, err := syscall.Getpgid(pid); err == nil && group == p.group {
					return true
				}
				return p.retainChild(pid)
			}
		}
		return false
	})
}

// A server can start its own process group. Pin its process before
// rechecking ancestry. Stop only that child, even if its number is reused.
func (p *preview) retainChild(pid int) bool {
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return false
	}
	parent, start := processIdentity(pid)
	key := record{Group: pid, Start: start}
	for depth := 0; parent > 1 && parent != p.group && depth < 64; depth++ {
		parent, _ = processIdentity(parent)
	}
	if start == 0 || parent != p.group || p.processRecord.Start == 0 || processStart(parent) != p.processRecord.Start || unix.PidfdSendSignal(fd, 0, nil, 0) != nil {
		unix.Close(fd)
		return false
	}
	if p.childStops[key] != nil {
		unix.Close(fd)
		return true
	}
	if len(p.childStops) >= 16 {
		unix.Close(fd)
		return false
	}
	if p.childStops == nil {
		p.childStops = make(map[record]func())
	}
	p.childStops[key] = func() {
		defer unix.Close(fd)
		if unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0) == nil {
			_, _ = unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 1000)
		}
	}
	return true
}
