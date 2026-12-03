package vault

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
)

const (
	secretDataPrefix     = "/v1/lgtm/data/server/"
	secretMetadataPrefix = "/v1/lgtm/metadata/server/"
	maxSecretNameBytes   = 256
)

// NtfyTokenSecret names the token of the owner's ntfy server, which the notifications send with
// each message. Stage 2, part 9, sprint E.
const NtfyTokenSecret = "notifications/ntfy-token"

// ErrSecretName reports a secret name outside the allowed form. No request is sent for it.
var ErrSecretName = errors.New("The secret name is invalid.")

// secretNamePattern is one or more segments of lower-case letters, digits and dashes,
// joined by single slashes. A name in this form is safe as part of a request path.
var secretNamePattern = regexp.MustCompile(`^[a-z0-9-]+(/[a-z0-9-]+)*$`)

// validSecretName refuses a name outside the form, and every name under link/, so that a
// named secret can never replace the link signing key.
func validSecretName(name string) bool {
	return len(name) <= maxSecretNameBytes && secretNamePattern.MatchString(name) &&
		name != "link" && !strings.HasPrefix(name, "link/")
}

// WriteSecret stores value under name, and replaces an earlier value.
func (c *Client) WriteSecret(ctx context.Context, name string, value []byte) error {
	if !validSecretName(name) {
		return ErrSecretName
	}
	token, err := c.currentToken(ctx)
	if err != nil {
		return err
	}
	encoded := base64.StdEncoding.EncodeToString(value)
	body, err := json.Marshal(map[string]map[string]string{"data": {"value_b64": encoded}})
	if err != nil {
		return ErrUnavailable
	}
	defer clear(body)
	status, payload, err := c.do(ctx, http.MethodPost, secretDataPrefix+name, token, body)
	clear(payload)
	if err != nil || (status != http.StatusOK && status != http.StatusNoContent) {
		return ErrUnavailable
	}
	return nil
}

// ReadSecret returns the latest value under name, and false when none is stored.
// A deleted entry counts as none.
func (c *Client) ReadSecret(ctx context.Context, name string) ([]byte, bool, error) {
	if !validSecretName(name) {
		return nil, false, ErrSecretName
	}
	token, err := c.currentToken(ctx)
	if err != nil {
		return nil, false, err
	}
	status, payload, err := c.do(ctx, http.MethodGet, secretDataPrefix+name, token, nil)
	defer clear(payload)
	if err != nil {
		return nil, false, ErrUnavailable
	}
	switch status {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, false, nil
	default:
		return nil, false, ErrUnavailable
	}
	var reply struct {
		Data *struct {
			Data *struct {
				Value *string `json:"value_b64"`
			} `json:"data"`
		} `json:"data"`
	}
	if json.Unmarshal(payload, &reply) != nil || reply.Data == nil || reply.Data.Data == nil ||
		reply.Data.Data.Value == nil {
		return nil, false, ErrUnavailable
	}
	value, err := base64.StdEncoding.DecodeString(*reply.Data.Data.Value)
	if err != nil {
		return nil, false, ErrUnavailable
	}
	return value, true, nil
}

// DeleteSecret removes the value under name with every earlier version and its metadata.
// A name without a value is not an error.
func (c *Client) DeleteSecret(ctx context.Context, name string) error {
	if !validSecretName(name) {
		return ErrSecretName
	}
	token, err := c.currentToken(ctx)
	if err != nil {
		return err
	}
	status, payload, err := c.do(ctx, http.MethodDelete, secretMetadataPrefix+name, token, nil)
	clear(payload)
	if err != nil || (status != http.StatusNoContent && status != http.StatusOK && status != http.StatusNotFound) {
		return ErrUnavailable
	}
	return nil
}
