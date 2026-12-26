package store

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Pause at the caller's cancellation check, after the writer passed the gate.
type pausedWriter struct {
	context.Context
	pause func()
}

func (c *pausedWriter) Err() error {
	if f := c.pause; f != nil {
		c.pause = nil
		f()
	}
	return c.Context.Err()
}

func TestGateShutsBeforeCommitCancellationIsRegistered(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig("sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	// Answer BEGIN, then record what actually reaches the wire. A canceled
	// commit can return an error even though the driver sent COMMIT.
	last := make(chan string, 1)
	cfg.ConnConfig.DialFunc = func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			db := pgproto3.NewBackend(server, server)
			if _, err := db.ReceiveStartupMessage(); err != nil {
				return
			}
			db.Send(&pgproto3.AuthenticationOk{})
			db.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
			for db.Flush() == nil {
				msg, err := db.Receive()
				query, ok := msg.(*pgproto3.Query)
				if err != nil || !ok {
					return
				}
				state := byte('T')
				if query.String != "begin" {
					last <- query.String
					state = 'I'
				}
				db.Send(&pgproto3.CommandComplete{CommandTag: []byte(query.String)})
				db.Send(&pgproto3.ReadyForQuery{TxStatus: state})
			}
		}()
		return client, nil
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var gate writeGate
	gate.ask()
	gate.answer(true)
	writer := &pausedWriter{Context: ctx}
	err = withTransaction(writer, pool, &gate, pgx.TxOptions{}, func(context.Context, pgx.Tx) error {
		writer.pause = func() { lateProbe(&gate) }
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("The paused write returned %v, want cancellation.", err)
	}
	select {
	case sql := <-last:
		if sql != "rollback" {
			t.Fatalf("The driver sent %q after the gate shut.", sql)
		}
	case <-ctx.Done():
		t.Fatal("The driver did not roll back.")
	}
}
