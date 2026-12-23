package voice

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// maxDescription limits an offer and an answer. Both are a few kilobytes of text.
const maxDescription = 64 << 10

// checkOffer accepts the connection that Studio's page offers: one audio track and one data
// channel. It runs before the server reads the provider's key.
func checkOffer(offer string) error {
	if len(offer) > maxDescription || !strings.HasPrefix(offer, "v=0") {
		return errors.New("invalid voice offer")
	}
	var media []string
	for line := range strings.Lines(offer) {
		if kind, found := strings.CutPrefix(line, "m="); found {
			kind, _, _ = strings.Cut(kind, " ")
			media = append(media, kind)
		}
	}
	if len(media) != 2 || strings.Join(media, " ") != "audio application" && strings.Join(media, " ") != "application audio" {
		return errors.New("a voice offer has one audio track and one data channel")
	}
	return nil
}

// signIn starts a session at the provider and returns its answer to the page's offer. The page and
// the provider then exchange the audio directly. The key stays in this request.
// Never follow redirects or surface provider headers, bodies or raw errors.
func signIn(ctx context.Context, address, key string, session packet, offer string) (string, error) {
	body, err := json.Marshal(packet{"session": session, "transport": packet{"type": "webrtc", "sdp": offer}})
	if err != nil {
		return "", err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Content-Type", "application/json")
	client := &http.Client{
		Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true, TLSHandshakeTimeout: 8 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(request)
	if err != nil {
		return "", connectionProblem(ctx, err)
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusUnauthorized:
		return "", errors.New("The voice provider rejected the API key. Check it in Add-ons.")
	case response.StatusCode == http.StatusForbidden:
		return "", errors.New("The voice provider denied access. Check the project's voice permissions.")
	case response.StatusCode == http.StatusTooManyRequests:
		return "", errors.New("The voice provider reported a usage limit. Check your quota or retry later.")
	case response.StatusCode >= 500:
		return "", errors.New("The voice provider is unavailable. Try again later.")
	case response.StatusCode != http.StatusCreated && response.StatusCode != http.StatusOK:
		return "", errors.New("The voice provider refused the connection.")
	}
	var reply struct {
		Transport struct{ Type, SDP string }
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 4*maxDescription))
	if err != nil {
		return "", connectionProblem(ctx, err)
	}
	if json.Unmarshal(raw, &reply) != nil || reply.Transport.Type != "webrtc" || !strings.HasPrefix(reply.Transport.SDP, "v=0") || len(reply.Transport.SDP) > maxDescription {
		return "", errors.New("The voice provider returned an unusable answer. Try again later.")
	}
	return reply.Transport.SDP, nil
}

func connectionProblem(ctx context.Context, err error) error {
	var certificate *tls.CertificateVerificationError
	var timeout net.Error
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return context.Canceled
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout():
		return errors.New("The voice provider connection timed out. Try again.")
	case errors.As(err, &certificate):
		return errors.New("Studio could not verify the voice provider's certificate.")
	default:
		return errors.New("Studio could not reach the voice provider. Check the server's network connection.")
	}
}
