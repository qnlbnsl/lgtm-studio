// Command drawings connects an isolated checkout and drawing engine to a server test.
// The test starts it as a program, because the server's tests must not import the runner.
package main

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync"

	"google.golang.org/protobuf/encoding/protodelim"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designroom"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designsession"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/serve"
)

type pipe struct {
	in  *bufio.Reader
	out sync.Mutex
}

func (*pipe) Roles() (bool, bool)  { return true, false }
func (*pipe) CloseRequest() error  { return nil }
func (*pipe) CloseResponse() error { return nil }

func (p *pipe) Send(v *linkv1.ServeRequest) error {
	p.out.Lock()
	defer p.out.Unlock()
	_, err := protodelim.MarshalTo(os.Stdout, v)
	return err
}

func (p *pipe) Receive() (*linkv1.ServeResponse, error) {
	v := new(linkv1.ServeResponse)
	return v, protodelim.UnmarshalFrom(p.in, v)
}

// The arguments are the workspace, the state folder and the drawing worker.
func main() {
	loc := checkout.Locator{Workspace: os.Args[1], StateDir: os.Args[2]}
	node, err := exec.LookPath("node")
	if err != nil {
		panic(err)
	}
	engine := designsession.New([]string{node, os.Args[3]})
	defer engine.Close()
	rooms := designroom.New(engine, loc)
	defer rooms.Close()
	// The stream ends when the test closes the standard input.
	_ = serve.New(serve.Options{Locator: loc, Designs: rooms, RunnerID: "machine", ImportStateDir: filepath.Join(os.Args[2], "imports"), ImportEditor: engine}).Serve(context.Background(), &pipe{in: bufio.NewReader(os.Stdin)})
}
