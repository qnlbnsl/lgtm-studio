package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
)

func websiteAdminCommand(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	command := settings.WebsiteAdminRequest{}
	switch {
	case len(args) == 1 && args[0] == "status":
	case len(args) == 3 && (args[0] == "apply" || args[0] == "failed" || args[0] == "recover"):
		revision, revErr := strconv.ParseUint(args[1], 10, 64)
		port, portErr := strconv.ParseUint(args[2], 10, 16)
		if revErr != nil || portErr != nil || revision == 0 || port == 0 {
			return exitUsage
		}
		command.Receipt = &settings.WebsiteReceipt{Revision: revision, Action: args[0], Port: uint32(port)}
	default:
		return exitUsage
	}
	key, err := io.ReadAll(io.LimitReader(stdin, 128))
	if err != nil {
		return exitFailed
	}
	command.Credential = strings.TrimSpace(string(key))
	body, err := json.Marshal(command)
	if err != nil {
		return exitFailed
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost/website-access", bytes.NewReader(body))
	if err != nil {
		return exitFailed
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", settings.WebsiteAdminSocket)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	response, err := client.Do(req)
	if err != nil {
		fmt.Fprintln(stderr, "The local website deployment socket did not answer.")
		return exitFailed
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(stderr, io.LimitReader(response.Body, 2048))
		return exitFailed
	}
	if _, err := io.Copy(stdout, io.LimitReader(response.Body, 2048)); err != nil {
		return exitFailed
	}
	return exitOK
}
