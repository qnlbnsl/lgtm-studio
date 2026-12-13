package toolsets

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

type probe struct {
	args    []string
	pattern *regexp.Regexp
	java    bool
}

var dotted = regexp.MustCompile(`^[0-9]+\.[0-9]+$`)

func Probe(ctx context.Context, name, program, scratch string, path []string) string {
	d := lookup(name)
	if d.binary == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	p := d.probe
	if p.args == nil {
		p.args = []string{"--version"}
	}
	cmd := exec.CommandContext(ctx, program, p.args...)
	cmd.Dir = scratch
	cmd.Env = []string{"PATH=" + strings.Join(append(append([]string{}, path...), "/usr/bin", "/bin"), string(os.PathListSeparator)),
		"GOTOOLCHAIN=local", "GOENV=off", "GOWORK=off", "COREPACK_ENABLE_NETWORK=0", "COREPACK_ENABLE_AUTO_PIN=0",
		"npm_config_offline=true", "npm_config_manage_package_manager_versions=false", "YARN_IGNORE_PATH=1", "YARN_ENABLE_NETWORK=0"}
	if name != "go" {
		cmd.Env = append(cmd.Env, "HOME="+scratch)
	}
	var out limitedOutput
	cmd.Stdout = &out
	if p.java {
		cmd.Stderr = &out
	}
	cmd.WaitDelay = 100 * time.Millisecond
	if cmd.Run() != nil {
		return ""
	}
	v := strings.TrimSpace(out.buf.String())
	if p.pattern != nil {
		value := p.pattern.FindStringSubmatch(v)
		if value == nil {
			return ""
		}
		v = value[1]
	}
	if p.java {
		v = normalizeJava(v)
	}
	if (name == "go" || p.java) && dotted.MatchString(v) {
		v += ".0"
	}
	if p.java && !strings.Contains(v, ".") {
		v += ".0.0"
	}
	if stableVersion(v) {
		return v
	}
	return ""
}

func normalizeJava(v string) string {
	v, _, _ = strings.Cut(v, "+")
	if legacy, ok := strings.CutPrefix(v, "1.8.0_"); ok {
		return "8.0." + legacy
	}
	parts := strings.Split(v, ".")
	if len(parts) == 4 {
		return strings.Join(parts[:3], ".")
	}
	return v
}

type limitedOutput struct{ buf bytes.Buffer }

func (w *limitedOutput) Write(p []byte) (int, error) {
	if len(p)+w.buf.Len() > 8192 {
		return 0, io.ErrShortWrite
	}
	return w.buf.Write(p)
}
