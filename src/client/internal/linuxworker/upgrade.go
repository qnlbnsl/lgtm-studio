package linuxworker

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const upgradeRequired = "upgrade_required"

var errUpgrade = errors.New("Studio could not safely update the Linux worker. Close running workers and check the installation")

//go:embed install.py
var installer string

// The packaged release stamps three decimal fields without a leading v.
// Refuse a downgrade, an unknown release format or a development build.
func newerRelease(old, target string) bool {
	parse := func(version string) []uint64 {
		fields := strings.Split(version, ".")
		if len(fields) != 3 {
			return nil
		}
		var parts []uint64
		for _, field := range fields {
			n, err := strconv.ParseUint(field, 10, 64)
			if err != nil || strconv.FormatUint(n, 10) != field {
				return nil
			}
			parts = append(parts, n)
		}
		return parts
	}
	from, to := parse(old), parse(target)
	return from != nil && to != nil && slices.Compare(from, to) < 0
}

func inspectWorker(target string, run func([]string) ([]byte, error)) (Status, string, error) {
	out, err := run(append(guestAccount(), client, "version"))
	if err != nil || len(out) > 80 {
		return Status{}, "", errUpgrade
	}
	old := strings.TrimSuffix(strings.TrimSuffix(string(out), "\n"), "\r")
	if old == "" || old != target && !newerRelease(old, target) {
		return Status{}, "", errUpgrade
	}
	argv, _ := command(old, []string{"status"}, false)
	out, err = run(argv)
	var reply struct {
		Status
		Enrollment *bool `json:"enrolled"`
	}
	if err != nil || json.Unmarshal(out, &reply) != nil || reply.State != ready || reply.Enrollment == nil ||
		*reply.Enrollment != (reply.MachineID != "") || *reply.Enrollment != (reply.Address != "") {
		return Status{}, "", errUpgrade
	}
	if old != target {
		// A pending upgrade never authorizes a join or exposes stale routing data.
		return Status{State: upgradeRequired, Message: "Update the installed Linux worker client to use this version of Studio."}, old, nil
	}
	reply.Status.Enrolled = *reply.Enrollment
	return reply.Status, old, nil
}

// Run a fixed installer in the verified distribution only. No user input,
// token, shell command, host filesystem path or Windows environment is passed.
func installCommand(old, target string, data []byte) ([]string, error) {
	if !newerRelease(old, target) || len(data) == 0 || len(data) > clientLimit {
		return nil, errUpgrade
	}
	return []string{"--distribution", distribution, "--user", "root", "--cd", "/", "--exec", "/usr/bin/env", "-i",
		"PATH=/usr/bin:/bin", "/usr/bin/python3", "-I", "-S", "-c", installer,
		old, target, strconv.Itoa(len(data)), fmt.Sprintf("%x", sha256.Sum256(data))}, nil
}
