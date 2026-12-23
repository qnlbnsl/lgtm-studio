package voice

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"

	ws "github.com/gorilla/websocket"
)

// The browser's authenticated socket ends at Studio. The provider sees a
// server runner. OpenAI refuses a server key if the request has any Origin.
// Never follow redirects or surface provider headers, bodies or raw errors.
func dialProvider(ctx context.Context, address, key string) (*ws.Conn, error) {
	var stop func() bool
	dialer := ws.Dialer{NetDialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err == nil {
			// Cancel an in-progress HTTP upgrade when the user hangs up.
			stop = context.AfterFunc(ctx, func() { c.Close() })
		}
		return c, err
	}}
	header := http.Header{"Authorization": {"Bearer " + key}}
	conn, resp, err := dialer.DialContext(ctx, address, header)
	if stop != nil {
		stop()
	}
	if err == nil {
		return conn, nil
	}
	if resp != nil {
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			return nil, errors.New("The voice provider rejected the API key. Check it in Add-ons.")
		case http.StatusForbidden:
			return nil, errors.New("The voice provider denied access. Check the project's voice permissions.")
		case http.StatusTooManyRequests:
			return nil, errors.New("The voice provider reported a usage limit. Check your quota or retry later.")
		}
		if resp.StatusCode >= 500 {
			return nil, errors.New("The voice provider is unavailable. Try again later.")
		}
		return nil, errors.New("The voice provider refused the connection.")
	}
	var certificate *tls.CertificateVerificationError
	var timeout net.Error
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return nil, context.Canceled
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout():
		return nil, errors.New("The voice provider connection timed out. Try again.")
	case errors.As(err, &certificate):
		return nil, errors.New("Studio could not verify the voice provider's certificate.")
	default:
		return nil, errors.New("Studio could not reach the voice provider. Check the server's network connection.")
	}
}
