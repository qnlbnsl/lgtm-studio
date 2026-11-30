package linktest

import (
	"flag"
	"os"
	"strconv"
	"testing"
)

// pairedParallel bounds how many paired cases of one test process run side by side. Each paired case starts a
// server, a client process and scripted agents. With the default of one case per processor, a few test processes
// of the pool oversubscribed the host on 2026-11-29, and waits for a condition timed out. An explicit
// -test.parallel on the command line wins.
const pairedParallel = 4

func TestMain(m *testing.M) {
	flag.Parse()
	explicit := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "test.parallel" {
			explicit = true
		}
	})
	if !explicit {
		if err := flag.Set("test.parallel", strconv.Itoa(pairedParallel)); err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}
