package previews

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Pin a single loopback TCP listener owned by this account, including its
// kernel socket identity and boot. Refuse wildcard or shared bindings.
func listenerID(port uint32) string {
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	file, err := os.Open("/proc/net/tcp")
	if err != nil {
		return ""
	}
	defer file.Close()
	suffix := fmt.Sprintf(":%04X", port)
	var found string
	rows := bufio.NewScanner(file)
	for rows.Scan() {
		row := strings.Fields(rows.Text())
		if len(row) < 10 || row[3] != "0A" || !strings.HasSuffix(row[1], suffix) {
			continue
		}
		if row[1] != "0100007F"+suffix || found != "" || row[7] != strconv.Itoa(os.Geteuid()) || row[9] == "0" {
			return ""
		}
		found = string(boot) + row[1] + " " + row[9]
	}
	if rows.Err() != nil {
		return ""
	}
	return found
}
