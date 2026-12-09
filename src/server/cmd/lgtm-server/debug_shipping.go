package main

// Temporary debug integration. Remove this file and the installation block in
// run to restore the ordinary server without any debug service dependency.
import (
	"encoding/json"
	"errors"
	"io"

	"github.com/qnlbnsl/lgtm-studio/src/debuglog"
)

func serverDebugLaunch(args []string, lookup func(string) (string, bool), stdout, stderr io.Writer) ([]string, io.Writer, io.Writer, func(), error) {
	// Administrative commands and health probes never attach, even when the
	// container's foreground server has an explicit debug environment.
	if len(args) > 0 && (args[0] == "health" || args[0] == "join-token" || args[0] == "website-admin") {
		return args, stdout, stderr, func() {}, nil
	}
	remaining, cfg, err := debuglog.ProcessArgs(args, lookup)
	if err != nil {
		return nil, stdout, stderr, func() {}, err
	}
	out, errout, close, err := installServerDebug(cfg, lookup, stdout, stderr)
	return remaining, out, errout, close, err
}

func installServerDebug(cfg *debuglog.ProcessConfig, lookup func(string) (string, bool), stdout, stderr io.Writer) (io.Writer, io.Writer, func(), error) {
	if cfg == nil {
		return stdout, stderr, func() {}, nil
	}
	cfg.Build = "server-development"
	var secrets []string
	if v, _ := lookup("LGTM_WEB_PASSWORD"); v != "" {
		secrets = append(secrets, v)
	}
	for _, name := range []string{"LGTM_POSTGRES_PASSWORD_FILE", "LGTM_OPENBAO_CREDENTIAL_FILE"} {
		path, _ := lookup(name)
		if path == "" {
			continue
		}
		value, err := debuglog.ReadCredential(path)
		if err != nil {
			return stdout, stderr, func() {}, errors.New("debug secret screening unavailable")
		}
		secrets = append(secrets, value)
		if name == "LGTM_OPENBAO_CREDENTIAL_FILE" {
			var fields map[string]string
			if json.Unmarshal([]byte(value), &fields) != nil {
				return stdout, stderr, func() {}, errors.New("debug vault screening unavailable")
			}
			for _, v := range fields {
				secrets = append(secrets, v)
			}
		}
	}
	p, err := debuglog.StartProcess(cfg, secrets)
	if err != nil {
		return stdout, stderr, func() {}, err
	}
	return p.Writer(stdout, "server", "stdout"), p.Writer(stderr, "server", "stderr"), p.Close, nil
}
