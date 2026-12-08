package sandbox

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// This file builds the private network of each agent on Linux (stage 2, part 12, sprint B, rules 52
// to 57). Bubblewrap gives the sandbox its own network namespace, and the client joins pasta to it
// before the sandbox's first program runs. Pasta forwards no port in either direction and maps no
// address to the machine's loopback, so outbound connections leave through the machine's network as
// connections of the owner's user, and the machine's loopback services stay unreachable.

// SystemPasta is preferred over the verified pasta in the adapter cache (rule 54).
const SystemPasta = "/usr/bin/pasta"

// DNSForward is the address that the sandbox's resolver file names. Pasta maps it to the first
// nameserver of the machine, which may be a loopback resolver that the sandbox cannot reach.
const DNSForward = "169.254.1.1"

// resolvConfName is the resolver file of the private network in the sandbox's folder.
const resolvConfName = "resolv.conf"

// pastaTimeout bounds pasta's set-up of a namespace. Pasta forks into the background after it.
const pastaTimeout = 10 * time.Second

// ChoosePasta returns the pasta that the client runs, when it exists and is owned by root in a
// folder that only root can change (rule 54). Empty means SystemPasta.
func ChoosePasta(path string) (string, bool) {
	if path == "" {
		path = SystemPasta
	}
	if !rootOwnedProgram(path) {
		return "", false
	}
	return path, true
}

// PastaArgs returns the command line that joins pasta to the network namespace of the process pid:
// no port is forwarded into the namespace or out of it (rule 53), the gateway address is not
// mapped to the machine's loopback, and DNSForward reaches the machine's first nameserver.
func PastaArgs(pasta string, pid int) []string {
	return []string{pasta, "--quiet", "--config-net",
		"--tcp-ports", "none", "--udp-ports", "none", "--tcp-ns", "none", "--udp-ns", "none",
		"--no-map-gw", "--dns-forward", DNSForward,
		strconv.Itoa(pid)}
}

// pastaArgs builds pasta's command line. A test replaces it with a command line that leaks.
var pastaArgs = PastaArgs

// network is the private network of one start. The child's ends of its two pipes go to bubblewrap
// as --info-fd and --block-fd; the parent's ends stay with the join.
type network struct {
	pasta string
	// pinned is the sealed, verified executable. The join owns it once it starts.
	pinned *os.File
	// info is read for the sandbox's first process, and block is written when pasta joined it.
	info, block *os.File
	// childInfo and childBlock are bubblewrap's ends. Close closes the parent's copies after the
	// start, so that the join sees the end of info when bubblewrap never ran.
	childInfo, childBlock *os.File
	joined                bool
}

// UsePrivateNetwork gives the plan its own network namespace with pasta joined to it (rule 52), and
// shows the resolver file of the private network over the machine's. It refuses a pasta that the
// client does not trust. A plan without it shares the machine's network (rules 24 and 57).
func (p *Plan) UsePrivateNetwork(pasta string) error {
	if p.net != nil {
		return errors.New("sandbox: the plan already has a private network")
	}
	program, ok := ChoosePasta(pasta)
	if !ok {
		return errors.New("sandbox: pasta is missing or not trusted: " + pasta)
	}
	return p.usePrivateNetwork(program)
}

// UsePinnedPrivateNetwork executes a sealed snapshot only when its bytes match the pinned digest.
// The runner also gives this digest to the launch guard. A system copy uses UsePrivateNetwork.
func (p *Plan) UsePinnedPrivateNetwork(path string, digest [32]byte) error {
	if p.net != nil {
		return errors.New("sandbox: the plan already has a private network")
	}
	if !filepath.IsAbs(path) || digest == ([32]byte{}) {
		return errors.New("sandbox: the pinned pasta is missing or not executable")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o100 == 0 {
		return errors.New("sandbox: the pinned pasta is missing or not executable")
	}
	fd, err := unix.MemfdCreate("pasta", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		return err
	}
	snapshot := os.NewFile(uintptr(fd), "pasta")
	// Ownership moves to the network only after all setup succeeds.
	defer func() {
		if snapshot != nil {
			snapshot.Close()
		}
	}()
	if _, err := io.Copy(snapshot, file); err != nil {
		return err
	}
	if err := snapshot.Chmod(0o500); err != nil {
		return err
	}
	// Seal before hashing, so neither a cache write nor a descriptor write can change
	// the bytes that will execute after verification.
	if _, err := unix.FcntlInt(snapshot.Fd(), unix.F_ADD_SEALS,
		unix.F_SEAL_WRITE|unix.F_SEAL_GROW|unix.F_SEAL_SHRINK|unix.F_SEAL_SEAL); err != nil {
		return err
	}
	if _, err := snapshot.Seek(0, io.SeekStart); err != nil {
		return err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, snapshot); err != nil || [32]byte(hash.Sum(nil)) != digest {
		return errors.New("sandbox: the pinned pasta checksum does not match")
	}
	if err := p.usePrivateNetwork(path); err != nil {
		return err
	}
	p.net.pinned, snapshot = snapshot, nil
	return nil
}

func (p *Plan) usePrivateNetwork(program string) error {
	// The temporary folder is state/sandbox/tmp/<hash>, so the sandbox's folder is two above it.
	source := filepath.Join(filepath.Dir(filepath.Dir(p.TempFolder)), resolvConfName)
	if err := writeResolvConf(source, "/etc/resolv.conf"); err != nil {
		return err
	}
	info, childInfo, err := os.Pipe()
	if err != nil {
		return err
	}
	childBlock, block, err := os.Pipe()
	if err != nil {
		info.Close()
		childInfo.Close()
		return err
	}
	p.net = &network{pasta: program, info: info, block: block, childInfo: childInfo, childBlock: childBlock}
	p.bind(resolvedTarget("/etc/resolv.conf"), source, false)
	return nil
}

// PrivateNetwork reports whether the plan has its own network namespace.
func (p *Plan) PrivateNetwork() bool { return p != nil && p.net != nil }

// JoinNetwork waits in the background for the sandbox of the plan to start, joins pasta to its
// network namespace, and then lets the sandbox's first program run. When pasta fails, it ends the
// sandbox, so that no program runs in a namespace that the client did not set up. The channel
// receives the outcome once. A plan without a private network returns nil.
//
// The caller calls it after Wrap and starts the command before it closes the plan.
func (p *Plan) JoinNetwork() <-chan error {
	if p == nil || p.net == nil || p.net.joined {
		return nil
	}
	p.net.joined = true
	done := make(chan error, 1)
	go func(n *network) { done <- n.join() }(p.net)
	return done
}

func (n *network) join() error {
	defer n.block.Close()
	defer n.info.Close()
	if n.pinned != nil {
		defer n.pinned.Close()
	}
	var info struct {
		ChildPID int `json:"child-pid"`
	}
	if err := json.NewDecoder(n.info).Decode(&info); err != nil || info.ChildPID <= 0 {
		return errors.New("sandbox: bubblewrap reported no process")
	}
	// The descriptor names the process itself, so a signal never reaches another process that
	// took its number.
	pidfd, err := unix.PidfdOpen(info.ChildPID, 0)
	if err != nil {
		return err
	}
	defer unix.Close(pidfd)
	ctx, cancel := context.WithTimeout(context.Background(), pastaTimeout)
	defer cancel()
	args := pastaArgs(n.pasta, info.ChildPID)
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	if n.pinned != nil {
		cmd.Path = "/proc/self/fd/3"
		// Passt selects its pasta behavior from the executable name in argv[0].
		cmd.Args[0] = "pasta"
		cmd.ExtraFiles = []*os.File{n.pinned}
	}
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.Dir = "/"
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		_ = unix.PidfdSendSignal(pidfd, unix.SIGKILL, nil, 0)
		return errors.New("sandbox: pasta did not join the sandbox: " + err.Error())
	}
	if _, err := n.block.Write([]byte{1}); err != nil {
		_ = unix.PidfdSendSignal(pidfd, unix.SIGKILL, nil, 0)
		return err
	}
	return nil
}

// close closes bubblewrap's ends in the parent. A join that never started closes its own ends too.
func (n *network) close() {
	if n == nil {
		return
	}
	n.childInfo.Close()
	n.childBlock.Close()
	if !n.joined {
		n.info.Close()
		n.block.Close()
		if n.pinned != nil {
			n.pinned.Close()
		}
	}
}

// bubblewrapNetworkArgs are bubblewrap's options of the private network, with the descriptors that
// follow the plan's own, from the number first.
func (n *network) bubblewrapArgs(first int) ([]string, []*os.File) {
	if n == nil {
		return nil, nil
	}
	return []string{"--unshare-net", "--info-fd", strconv.Itoa(first), "--block-fd", strconv.Itoa(first + 1)},
		[]*os.File{n.childInfo, n.childBlock}
}

// writeResolvConf writes the resolver file of the private network from the machine's file: each
// nameserver on a loopback address, which the sandbox cannot reach, becomes DNSForward. Every
// other line stays. A running sandbox keeps the file that it mounted.
func writeResolvConf(target, host string) error {
	data, _ := os.ReadFile(host)
	text := ResolvConf(data)
	if err := prepareFolder(filepath.Dir(target)); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(target), ".resolv.conf-")
	if err != nil {
		return err
	}
	_, err = file.Write(text)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(file.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(file.Name(), target)
	}
	if err != nil {
		_ = os.Remove(file.Name())
	}
	return err
}

// ResolvConf returns the resolver file of the private network for the machine's file.
func ResolvConf(host []byte) []byte {
	var out bytes.Buffer
	named, forwarded := false, false
	scanner := bufio.NewScanner(bytes.NewReader(host))
	for scanner.Scan() {
		line := scanner.Text()
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "nameserver" {
			named = true
			if ip := net.ParseIP(fields[1]); ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
				if !forwarded {
					forwarded = true
					out.WriteString("nameserver " + DNSForward + "\n")
				}
				continue
			}
		}
		out.WriteString(line + "\n")
	}
	if !named {
		out.WriteString("nameserver " + DNSForward + "\n")
	}
	return out.Bytes()
}

// resolvedTarget returns the path that a link at path finally names, so that a mount lands on the
// file itself and not on the link. A link to a missing file keeps the name that it gives.
func resolvedTarget(path string) string {
	for range 16 {
		target, err := os.Readlink(path)
		if err != nil {
			return path
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		path = filepath.Clean(target)
	}
	return path
}

// probePrivateNetwork runs the two checks of rule 55 in a sandbox with a private network: a
// connection to a loopback port that the client opened outside fails, also through the gateway
// address, and a name lookup succeeds (rule 56).
func probePrivateNetwork(ctx context.Context, program string, opts ProbeOptions) (State, string) {
	pasta, ok := ChoosePasta(opts.Pasta)
	if ok {
		if err := runNetworkProbe(ctx, program, opts, func(plan *Plan) error { return plan.UsePrivateNetwork(pasta) }); err != nil {
			return StateRefused, ""
		}
		return StateWorks, pasta
	}
	if opts.PinnedPasta == "" {
		return StateMissing, ""
	}
	if err := runNetworkProbe(ctx, program, opts, func(plan *Plan) error {
		return plan.UsePinnedPrivateNetwork(opts.PinnedPasta, opts.PinnedPastaSHA256)
	}); err != nil {
		return StateRefused, ""
	}
	return StateWorks, opts.PinnedPasta
}

// gatewayAddresses returns the default gateways of the network namespace, from /proc/net/route.
// Pasta maps the gateway to the machine's loopback unless it is told not to.
func gatewayAddresses() []string {
	data, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n")[1:] {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[1] != "00000000" {
			continue
		}
		raw, err := hex.DecodeString(fields[2])
		if err != nil || len(raw) != 4 {
			continue
		}
		// The table holds the address in the byte order of the machine, which is little-endian
		// on every platform that the client supports.
		out = append(out, net.IPv4(raw[3], raw[2], raw[1], raw[0]).String())
	}
	return out
}
