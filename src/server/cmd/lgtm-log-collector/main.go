package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/debuglog"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/diagnostics"
)

func run() error {
	listen := flag.String("listen", "127.0.0.1:0", "Literal private interface and port; zero allocates a throwaway port.")
	pairing := flag.String("pairing-file", "", "Create a new private pairing file for Desktop Settings instead of printing a launcher.")
	dir := flag.String("dir", "", "Private output directory.")
	material := flag.String("credentials-dir", "", "Private TLS and credential directory; defaults beside output.")
	certFile := flag.String("cert", "", "Optional certificate file.")
	keyFile := flag.String("key", "", "Optional private key file.")
	credentialFile := flag.String("credential-file", "", "Optional private bearer credential file.")
	l := diagnostics.DefaultLimits()
	flag.Int64Var(&l.FileBytes, "file-bytes", l.FileBytes, "Component rotation cap.")
	flag.Int64Var(&l.SessionBytes, "session-bytes", l.SessionBytes, "Session disk cap.")
	flag.Int64Var(&l.TotalBytes, "total-bytes", l.TotalBytes, "Global disk cap.")
	flag.DurationVar(&l.Retention, "retention", l.Retention, "File retention.")
	flag.Parse()
	if *dir == "" {
		return fmt.Errorf("--dir is required")
	}
	if e := diagnostics.ValidateListen(*listen); e != nil {
		return e
	}
	host, _, _ := net.SplitHostPort(*listen)
	if *material == "" {
		*material = filepath.Clean(*dir) + "-credentials"
	}
	cert, token, pin, e := diagnostics.Provision(*material, host)
	if e != nil {
		return e
	}
	if (*certFile == "") != (*keyFile == "") {
		return fmt.Errorf("--cert and --key must be supplied together")
	}
	if *certFile != "" {
		cert, e = tls.LoadX509KeyPair(*certFile, *keyFile)
		if e != nil {
			return e
		}
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			return err
		}
		if err = leaf.VerifyHostname(host); err != nil {
			return err
		}
		pin = debuglog.CertificatePin(leaf)
	}
	if *credentialFile != "" {
		token, e = debuglog.ReadCredential(*credentialFile)
		if e != nil {
			return e
		}
	}
	collector, e := diagnostics.NewCollector(*dir, map[string]string{"development": token}, l)
	if e != nil {
		return e
	}
	defer collector.Close()
	listener, e := net.Listen("tcp", *listen)
	if e != nil {
		return e
	}
	server := &http.Server{Handler: collector, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 8192, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}, ErrorLog: log.New(os.Stderr, "collector: ", 0)}
	// Limit accepted connections before HTTP allocates per-connection buffers.
	limited := diagnostics.LimitListener(listener, 16)
	if *pairing != "" {
		if err := debuglog.WritePairing(*pairing, listener.Addr().String(), pin, token); err != nil {
			listener.Close()
			return err
		}
		fmt.Printf("Collector ready on %s. Select the private pairing file in Settings > Debug.\n", listener.Addr())
	} else {
		fmt.Printf("Collector ready on %s. In src/client/electron on the Mac, paste this one command:\n\n%s\n\n", listener.Addr(), diagnostics.LaunchCommand(listener.Addr().String(), pin, token))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		deadline, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(deadline)
	}()
	e = server.Serve(tls.NewListener(limited, server.TLSConfig))
	if e == http.ErrServerClosed {
		return nil
	}
	return e
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
