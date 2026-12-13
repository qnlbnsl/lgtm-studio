package linuxworker

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestWorkerUpgradeStatus(t *testing.T) {
	const saved = `{"state":"ready","enrolled":true,"address":"https://server.invalid","machineId":"machine"}`
	for _, tc := range []struct{ old, target, response, want string }{
		{"1.0.9", "1.0.10", saved, upgradeRequired},
		{"1.0.9", "2.0.0", `{"state":"ready","enrolled":false}`, upgradeRequired},
		{"1.0.9", "1.0.9", saved, ready},
		{"1.0.10", "1.0.9", saved, ""},
		{"1.0.9", "1.0.10", "busy", ""},
		{"1.0.9", "1.0.10", `{"state":"ready"}`, ""},
		{"1.0.9", "1.0.10", `{"state":"ready","enrolled":true}`, ""},
		{"1.0.9", "1.0.10", `{"state":"unavailable","enrolled":false}`, ""},
		{"1.0.9-dev", "1.0.10", saved, ""},
		{"1.0.9", "2.00.0", saved, ""},
		{"1.0.9\nrun", "1.0.10", saved, ""},
	} {
		t.Run(tc.old+"-"+tc.target, func(t *testing.T) {
			calls := 0
			got, old, err := inspectWorker(tc.target, func(args []string) ([]byte, error) {
				calls++
				if calls == 1 && slices.Equal(args, append(guestAccount(), client, "version")) {
					return []byte(tc.old + "\r\n"), nil
				}
				expected, _ := command(tc.old, []string{"status"}, false)
				if calls != 2 || !slices.Equal(args, expected) {
					t.Fatalf("unexpected command %q", args)
				}
				if tc.response == "busy" {
					return nil, errors.New("locked")
				}
				return []byte(tc.response), nil
			})
			if got.State != tc.want || (err == nil) != (tc.want != "") || err == nil && old != tc.old {
				t.Fatalf("status %v %v", got, err)
			}
			if got.State == ready && (!got.Enrolled || got.MachineID != "machine" || got.Address != "https://server.invalid") {
				t.Fatal("lost enrollment", got)
			}
			if got.State == upgradeRequired && (got.Enrolled || got.MachineID != "" || got.Address != "") {
				t.Fatal("pending upgrade advertised an enrollment", got)
			}
		})
	}
}

func TestWorkerUpgradeCommand(t *testing.T) {
	if _, err := command("1.2.3", []string{"upgrade"}, false); err == nil {
		t.Fatal("upgrade exposed as an ordinary guest command")
	}
	for _, version := range []string{"", "1.2.3", "1.2.2", "1.2.4-dev", "--help", "1.2.4;exit", "2.3", "v1.2.4"} {
		if _, err := installCommand("1.2.3", version, []byte("payload")); err == nil {
			t.Fatalf("accepted %q", version)
		}
	}
	args, err := installCommand("1.2.3", "1.2.4", []byte("payload"))
	want := []string{"--distribution", distribution, "--user", "root", "--cd", "/", "--exec", "/usr/bin/env", "-i", "PATH=/usr/bin:/bin", "/usr/bin/python3", "-I", "-S", "-c", installer, "1.2.3", "1.2.4", "7"}
	if err != nil || len(args) != len(want)+1 || !slices.Equal(args[:len(want)], want) || len(args[len(want)]) != 64 || strings.Contains(strings.Join(args, " "), "payload") {
		t.Fatal("unexpected upgrade command", err)
	}
}
