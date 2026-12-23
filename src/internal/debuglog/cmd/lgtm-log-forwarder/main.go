package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/qnlbnsl/lgtm-studio/src/internal/debuglog"
)

func main() {
	var cfg debuglog.HelperConfig
	flag.StringVar(&cfg.Destination, "destination", "", "Collector host and port.")
	flag.StringVar(&cfg.Pin, "pin", "", "Collector certificate pin.")
	flag.StringVar(&cfg.CredentialFile, "credential-file", "", "Private credential reference.")
	flag.StringVar(&cfg.SecretFile, "secret-file", "", "Development password reference.")
	flag.StringVar(&cfg.Session, "session", "", "Launch session.")
	flag.StringVar(&cfg.Generation, "generation", "", "Launch generation.")
	flag.StringVar(&cfg.Build, "build", "development", "Component build.")
	flag.BoolVar(&cfg.Public, "allow-public", false, "Allow public destinations for this launch.")
	flag.BoolVar(&cfg.View, "view", false, "Include screened records in private status output. Without a destination, capture only locally.")
	flag.StringVar(&cfg.PairingFile, "pairing-file", "", "Private collector pairing file.")
	flag.Parse()
	if e := debuglog.RunHelper(context.Background(), cfg, os.Stdin, os.Stdout); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
