// Command test-suite is the scripted test program of the paired checks of the testing client (stage
// 2, part 11, docs/specs/2026-12-02-testing-client-design.md). A suite of the kind command lists
// its items and runs each one with it:
//
//	test-suite list <script>         prints the items of the script, one on each line
//	test-suite run <script> <item>   runs the steps of one item
//
// The script is a JSON file in the source: an object whose keys are the items and whose values are
// lists of steps. Each step sets one field. The fixture receives the reports over
// loopback, so the job needs no access to the test process's folders.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"

	"time"

	"github.com/jackc/pgx/v5"
)

// step is one step of an item. Exactly one field is set.
type step struct {
	// Sleep waits for a duration, such as 2s.
	Sleep string `json:"sleep,omitempty"`
	// Print writes a line to the standard output.
	Print string `json:"print,omitempty"`
	// Fail writes a line to the standard output and ends the item with status 1.
	Fail string `json:"fail,omitempty"`
	// Wait waits for a signal from the fixture.
	Wait string `json:"wait,omitempty"`
	// Postgres connects to the address in this variable and reports what the database says of
	// itself. A failed connection fails the item.
	Postgres string `json:"postgres,omitempty"`
	// AllocateMiB allocates and touches this many mebibytes, and holds them for a moment.
	AllocateMiB int `json:"allocate_mib,omitempty"`
	// HoldLock holds a lock until another item encounters it.
	HoldLock string `json:"hold_lock,omitempty"`
	// FailWhileLocked fails when the holder has the lock, and passes after it releases it.
	FailWhileLocked string `json:"fail_while_locked,omitempty"`
}

// report is what an item sent to the loopback observer.
type report struct {
	Item        string    `json:"item"`
	Group       string    `json:"group"`
	PID         int       `json:"pid"`
	Folder      string    `json:"folder"`
	Environment []string  `json:"environment"`
	Started     time.Time `json:"started"`
	Ended       time.Time `json:"ended,omitzero"`
	Database    *database `json:"database,omitempty"`
}

// database is what the database of a suite said of itself.
type database struct {
	// FSync is the setting fsync, off for the database of a part.
	FSync   string `json:"fsync"`
	Limited bool   `json:"limited"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 2 && args[0] == "list":
		script, err := readScript(args[1])
		if err != nil {
			return err
		}
		items := make([]string, 0, len(script))
		for item := range script {
			items = append(items, item)
		}
		slices.Sort(items)
		for _, item := range items {
			fmt.Println(item)
		}
		return nil
	case len(args) == 3 && args[0] == "run":
		script, err := readScript(args[1])
		if err != nil {
			return err
		}
		steps, found := script[args[2]]
		if !found {
			return fmt.Errorf("The script has no item %s.", args[2])
		}
		return runItem(args[2], steps)
	}
	return errors.New("Use test-suite list <script> or test-suite run <script> <item>.")
}

func readScript(path string) (map[string][]step, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("Could not read the script %s.", path)
	}
	var script map[string][]step
	if json.Unmarshal(data, &script) != nil {
		return nil, fmt.Errorf("The script %s is not valid JSON.", path)
	}
	return script, nil
}

func runItem(item string, steps []step) error {
	folder, _ := os.Getwd()
	environment := os.Environ()
	slices.Sort(environment)
	r := report{Item: item, PID: os.Getpid(), Folder: folder, Environment: environment, Started: time.Now()}
	if group, err := os.ReadFile("/proc/self/cgroup"); err == nil {
		r.Group = string(group)
	}
	observer := os.Getenv("TEST_SUITE_REPORTS")
	target, err := url.Parse(observer)
	if observer != "" && (err != nil || target.Scheme != "http" || target.Hostname() != "127.0.0.1") {
		return errors.New("The fixture requires a local observer.")
	}
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	write := func() {
		if observer == "" {
			return
		}
		data, _ := json.Marshal(r)
		res, err := client.Post(observer, "application/json", bytes.NewReader(data))
		if err == nil {
			res.Body.Close()
		}
	}
	write()
	for _, s := range steps {
		switch {
		case s.Sleep != "":
			duration, err := time.ParseDuration(s.Sleep)
			if err != nil {
				return errors.New("A sleep of the script is not a duration.")
			}
			time.Sleep(duration)
		case s.Print != "":
			fmt.Println(s.Print)
		case s.Fail != "":
			r.Ended = time.Now()
			write()
			return errors.New(s.Fail)
		case s.Wait != "":
			for {
				res, err := client.Get(observer + "?wait=" + url.QueryEscape(s.Wait))
				if err != nil {
					return err
				}
				res.Body.Close()
				if res.StatusCode == http.StatusOK {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
		case s.HoldLock != "":
			if err := holdLock(s.HoldLock); err != nil {
				return err
			}
		case s.FailWhileLocked != "":
			if err := failWhileLocked(s.FailWhileLocked); err != nil {
				r.Ended = time.Now()
				write()
				return err
			}
		case s.Postgres != "":
			found, err := inspect(os.Getenv(s.Postgres))
			if err != nil {
				return err
			}
			r.Database = found
			write()
		case s.AllocateMiB > 0:
			held := make([][]byte, 0, s.AllocateMiB)
			for range s.AllocateMiB {
				block := make([]byte, 1<<20)
				for i := 0; i < len(block); i += 4096 {
					block[i] = 1
				}
				held = append(held, block)
			}
			time.Sleep(200 * time.Millisecond)
			fmt.Printf("Allocated %d MiB.\n", len(held))
		}
	}
	r.Ended = time.Now()
	write()
	return nil
}

func holdLock(lock string) error {
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		return err
	}
	defer os.Remove(lock)
	if err := waitForLockMarker(lock + ".seen"); err != nil {
		return err
	}
	return os.WriteFile(lock+".released", nil, 0o600)
}

func failWhileLocked(lock string) error {
	if _, err := os.Stat(lock + ".released"); err == nil {
		return nil
	}
	if err := waitForLockMarker(lock); err != nil {
		return err
	}
	if err := os.WriteFile(lock+".seen", nil, 0o600); err != nil {
		return err
	}
	return fmt.Errorf("%s was held", lock)
}

func waitForLockMarker(path string) error {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("Timed out waiting for %s.", path)
}

// The test login must be able to create databases without reading host files.
func inspect(address string) (*database, error) {
	if address == "" {
		return nil, errors.New("The variable of the database is empty.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, address)
	if err != nil {
		return nil, fmt.Errorf("Could not connect to the database: %v", err)
	}
	defer conn.Close(context.Background())
	var found database
	err = conn.QueryRow(ctx, `SELECT current_setting('fsync'),
        rolcreatedb AND NOT rolsuper AND NOT pg_has_role(current_user,'pg_read_server_files','MEMBER')
        FROM pg_roles WHERE rolname=current_user`).Scan(&found.FSync, &found.Limited)
	if err != nil {
		return nil, fmt.Errorf("The database did not answer: %v", err)
	}
	return &found, nil
}
