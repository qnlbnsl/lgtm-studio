package terminal

import (
	"bytes"
	"io"
	"os"
	"testing"
	"time"
)

func TestAgentGateAndQueueLimitLeaveTheDeliveryEligible(t *testing.T) {
	t.Parallel()
	for _, closeGate := range []bool{true, false} {
		name := "over a mebibyte"
		if closeGate {
			name = "run mode change"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			program, master, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			defer master.Close()
			h := &AgentHost{k: &keeper{agent: reviewAgentTerminal(), master: master}}
			hold := h.k.beginHold()
			hold.awaitReceipt(time.Minute)
			defer hold.Release()
			first := []byte("accepted before gate")
			if !closeGate {
				first = bytes.Repeat([]byte("a"), heldKeysLimit)
			}
			h.k.input(first)
			reading := make(chan []byte, 1)
			go func() {
				got := make([]byte, len(first)+1)
				n, _ := io.ReadFull(program, got)
				reading <- got[:n]
			}()
			finished := make(chan struct{})
			if closeGate {
				h.RefuseInput(true)
				h.k.input([]byte("refused"))
			} else {
				go func() {
					h.k.input([]byte("b"))
					close(finished)
				}()
				select {
				case <-finished:
					t.Fatal("The overflow frame was written before the hold ended.")
				case <-time.After(40 * time.Millisecond):
				}
			}
			if !hold.Release() {
				t.Fatal("The active hold could no longer be claimed.")
			}
			if closeGate {
				h.RefuseInput(false)
				h.k.input([]byte("b"))
			} else {
				select {
				case <-finished:
				case <-time.After(2 * time.Second):
					t.Fatal("The overflow frame remained blocked after the hold ended.")
				}
			}
			select {
			case got := <-reading:
				if !bytes.Equal(got, append(first, 'b')) {
					t.Fatalf("The program read %d bytes out of order or got refused input.", len(got))
				}
			case <-time.After(2 * time.Second):
				t.Fatal("The program did not receive the accepted input.")
			}
		})
	}
}
