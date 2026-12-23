// Command lgtm-log-capture attaches an explicitly selected existing process log
// to a temporary collector session. It owns no product process lifecycle.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/qnlbnsl/lgtm-studio/src/internal/debuglog"
)

func run(args []string, input io.Reader, stderr io.Writer) int {
	args, cfg, err := debuglog.ProcessArgs(args, os.LookupEnv)
	if err != nil || cfg == nil {
		fmt.Fprintln(stderr, "An explicit debug destination, pin, credential file and session are required.")
		return 2
	}
	flags := flag.NewFlagSet("lgtm-log-capture", flag.ContinueOnError)
	flags.SetOutput(stderr)
	component := flags.String("component", "", "Existing capture source: database, vault, editor or adapter.")
	agent := flags.String("agent", "", "Agent identifier for a keeper log.")
	start := flags.String("start", "", "Start identifier for a keeper log.")
	var secretFiles []string
	flags.Func("secret-file", "Private secret file to register before reading output.", func(path string) error { secretFiles = append(secretFiles, path); return nil })
	if flags.Parse(args) != nil || flags.NArg() != 0 {
		return 2
	}
	switch *component {
	case "database", "vault", "editor", "adapter":
	default:
		fmt.Fprintln(stderr, "An existing capture source is required.")
		return 2
	}
	var secrets []string
	for _, path := range secretFiles {
		value, err := debuglog.ReadMaskValue(path)
		if err != nil {
			fmt.Fprintln(stderr, "Secret screening unavailable.")
			return 2
		}
		secrets = append(secrets, value)
	}
	p, err := debuglog.StartProcess(cfg, secrets)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	defer p.Close()
	_, err = io.Copy(p.Stream(io.Discard, *component, "stdout", *agent, *start), input)
	if err != nil {
		fmt.Fprintln(stderr, "The capture input stopped.")
		return 1
	}
	return 0
}
func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stderr)) }
