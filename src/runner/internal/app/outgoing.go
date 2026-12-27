package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/link"
)

const maxClaudeSignInBytes = 64 << 10

func claudeSignInReader(getenv func(string) string) func() []string {
	home := getenv("HOME")
	if home == "" {
		return nil
	}
	read := claudeRunnerSignInReader(getenv, claudeSignInPath(home), false)
	return func() []string {
		values, _ := read()
		return values
	}
}

// claudeRunnerSignInReader reads the selected recipe's explicit credential file.
// A keychain-only recipe may have no file.
func claudeRunnerSignInReader(_ func(string) string, path string, allowMissing bool) func() ([]string, error) {
	var seenFile atomic.Bool
	return func() ([]string, error) {
		file, err := openScreeningFile(path)
		if err != nil {
			if allowMissing && !seenFile.Load() && errors.Is(err, os.ErrNotExist) {
				return nil, nil
			}
			return nil, link.ErrCredentialScreening
		}
		seenFile.Store(true)
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxClaudeSignInBytes {
			return nil, link.ErrCredentialScreening
		}
		data, err := io.ReadAll(io.LimitReader(file, maxClaudeSignInBytes+1))
		if err != nil || len(data) > maxClaudeSignInBytes {
			return nil, link.ErrCredentialScreening
		}
		var credentials *struct {
			OAuth struct {
				AccessToken  string `json:"accessToken"`
				RefreshToken string `json:"refreshToken"`
			} `json:"claudeAiOauth"`
		}
		if json.Unmarshal(data, &credentials) != nil || credentials == nil {
			return nil, link.ErrCredentialScreening
		}
		return secretForms(credentials.OAuth.AccessToken, credentials.OAuth.RefreshToken), nil
	}
}

// codexRunnerSignInReader reads the sign-in file of Codex, auth.json in the Codex home. The guard
// removes an inherited CODEX_HOME, so a Codex agent uses the folder .codex in the home folder. Codex
// keeps its sign-in in the system's keyring when it is configured so, and then there is no file.
// The values are the API key and the tokens of a ChatGPT sign-in.
func codexRunnerSignInReader(path string) func() ([]string, error) {
	var seenFile atomic.Bool
	return func() ([]string, error) {
		file, err := openScreeningFile(path)
		if err != nil {
			if !seenFile.Load() && errors.Is(err, os.ErrNotExist) {
				return nil, nil
			}
			return nil, link.ErrCredentialScreening
		}
		seenFile.Store(true)
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxClaudeSignInBytes {
			return nil, link.ErrCredentialScreening
		}
		data, err := io.ReadAll(io.LimitReader(file, maxClaudeSignInBytes+1))
		if err != nil || len(data) > maxClaudeSignInBytes {
			return nil, link.ErrCredentialScreening
		}
		values, ok := codexSessionValues(data)
		if !ok {
			return nil, link.ErrCredentialScreening
		}
		return secretForms(values...), nil
	}
}

// codexSessionValues returns the secrets of a Codex auth.json: the API key and the tokens of a
// ChatGPT sign-in. It is false for a document that is not a JSON object.
func codexSessionValues(data []byte) ([]string, bool) {
	var credentials *struct {
		APIKey *string `json:"OPENAI_API_KEY"`
		Tokens *struct {
			IDToken      string `json:"id_token"`
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
		} `json:"tokens"`
	}
	if json.Unmarshal(data, &credentials) != nil || credentials == nil {
		return nil, false
	}
	var values []string
	if credentials.APIKey != nil {
		values = append(values, *credentials.APIKey)
	}
	if tokens := credentials.Tokens; tokens != nil {
		values = append(values, tokens.IDToken, tokens.AccessToken, tokens.RefreshToken)
	}
	return values, true
}

// codexSessionTokens returns the secrets of a Codex session that the server hands out, which holds
// an object tokens with access_token and refresh_token.
func codexSessionTokens(data []byte) ([]string, bool) {
	var session struct {
		Tokens *struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
		} `json:"tokens"`
	}
	if json.Unmarshal(data, &session) != nil || session.Tokens == nil ||
		session.Tokens.AccessToken == "" || session.Tokens.RefreshToken == "" {
		return nil, false
	}
	return codexSessionValues(data)
}

// codexSessionsReader reads the session file of each Codex sign-in that the runner holds,
// sign-ins/codex/<sign-in id>/auth.json in the state folder (stage 2, part 6, rule 33). It reads
// them on every refresh of the filter, so a renewal that Codex wrote is masked from then on.
func codexSessionsReader(stateDir string) func() ([]string, error) {
	sessions := filepath.Join(stateDir, "sign-ins", "codex")
	return func() ([]string, error) {
		entries, err := os.ReadDir(sessions)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			// No folder holds no session, also when the state path is not a folder at all.
			return nil, nil
		}
		if err != nil {
			return nil, link.ErrCredentialScreening
		}
		var values []string
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			found, err := codexRunnerSignInReader(filepath.Join(sessions, entry.Name(), "auth.json"))()
			if err != nil {
				return nil, err
			}
			values = append(values, found...)
		}
		return values, nil
	}
}

// joinSignInSources reads every source. The first error wins, because a sign-in that cannot be
// read must not leave its values outside the filter.
func joinSignInSources(sources ...func() ([]string, error)) func() ([]string, error) {
	return func() ([]string, error) {
		var values []string
		for _, source := range sources {
			if source == nil {
				continue
			}
			found, err := source()
			if err != nil {
				return nil, err
			}
			values = append(values, found...)
		}
		return values, nil
	}
}

// signInCaller is the link's caller of GetSignIn.
type signInCaller interface {
	GetSignIn(ctx context.Context, signInID string) (*linkv1.GetSignInResponse, error)
}

// filteredSignIns hands the runner each sign-in that the server holds, after the output filter
// learned its secret in every form that secretForms makes (stage 2, part 6, rules 32 and 74). The
// filter keeps it, and the keepers receive the new list through FilterSecrets (rule 35). The owner's
// own sign-in files stay in the filter's source (rule 34).
type filteredSignIns struct {
	calls  signInCaller
	filter *link.OutgoingFilter
	// puts is the link's caller of PutSignIn, for the sign-in attempts (runner.SignInStore).
	puts signInPutter
}

// signInPutter is the link's caller of PutSignIn.
type signInPutter interface {
	PutSignIn(ctx context.Context, request *linkv1.PutSignInRequest) (*linkv1.PutSignInResponse, error)
}

// MaskSignIn makes the filter mask a secret that a sign-in attempt read on this machine, in every
// form that secretForms makes, before anything that holds it is relayed (rule 74). The keepers get
// the new list through FilterSecrets.
func (s filteredSignIns) MaskSignIn(values ...string) {
	s.filter.AddSecrets(secretForms(values...)...)
}

// PutSignIn stores the sign-in that an attempt read. Its secret is masked already.
func (s filteredSignIns) PutSignIn(ctx context.Context, request *linkv1.PutSignInRequest) (*linkv1.PutSignInResponse, error) {
	if s.puts == nil {
		return nil, link.ErrCallRefused
	}
	return s.puts.PutSignIn(ctx, request)
}

func (s filteredSignIns) LocalModelKey(ctx context.Context, base string) (string, error) {
	keys, ok := s.calls.(interface {
		LocalModelKey(context.Context, string) (string, error)
	})
	if !ok {
		return "", link.ErrCallRefused
	}
	key, err := keys.LocalModelKey(ctx, base)
	if key != "" {
		s.filter.AddSecrets(secretForms(key)...)
	}
	return key, err
}

func (s filteredSignIns) GetSignIn(ctx context.Context, signInID string) (*linkv1.GetSignInResponse, error) {
	response, err := s.calls.GetSignIn(ctx, signInID)
	if err != nil {
		return nil, err
	}
	switch material := response.GetMaterial().(type) {
	case *linkv1.GetSignInResponse_ClaudeToken:
		s.filter.AddSecrets(secretForms(material.ClaudeToken)...)
	case *linkv1.GetSignInResponse_ApiKey:
		s.filter.AddSecrets(secretForms(material.ApiKey)...)
	case *linkv1.GetSignInResponse_SessionDocument:
		if doc, ok := registryhome.Decode(material.SessionDocument); ok {
			// Mask the saved account before a login check or native profile can use it.
			s.MaskSignIn(doc.SecretValues()...)
			break
		}
		// The response carries one document without a harness name. Mask each recognized
		// credential shape before the runner receives it.
		codex, isCodex := codexSessionTokens(material.SessionDocument)
		cursor, isCursor := agents.CursorSessionSecrets(material.SessionDocument)
		agy, isAntigravity := agents.AntigravitySessionSecrets(material.SessionDocument)
		if !isCodex && !isCursor && !isAntigravity {
			return nil, link.ErrCallRefused
		}
		s.filter.AddSecrets(secretForms(append(append(codex, cursor...), agy...)...)...)
	case *linkv1.GetSignInResponse_Platform:
		values, ok := agents.PlatformSecrets(material.Platform)
		if !ok {
			return nil, link.ErrCallRefused
		}
		s.filter.AddSecrets(secretForms(values...)...)
	default:
		return nil, link.ErrCallRefused
	}
	return response, nil
}

func secretForms(values ...string) []string {
	var forms []string
	for _, value := range values {
		if value == "" {
			continue
		}
		raw := []byte(value)
		forms = append(forms, value, hex.EncodeToString(raw),
			base64.StdEncoding.EncodeToString(raw), base64.RawStdEncoding.EncodeToString(raw),
			base64.URLEncoding.EncodeToString(raw), base64.RawURLEncoding.EncodeToString(raw))
	}
	return forms
}

type outgoingHandler struct {
	handler slog.Handler
	filter  *link.OutgoingFilter
	scopes  []logScope
	// dropped counts the records that the filter withheld while the screening was unavailable. Every
	// scope of one logger shares it, and the first record after recovery writes it (issue 1703).
	dropped *atomic.Uint64
}

type logScope struct {
	group string
	attrs []slog.Attr
}

func newOutgoingLogger(output io.Writer, filter *link.OutgoingFilter, observers ...slog.Handler) *slog.Logger {
	var handler slog.Handler = slog.NewJSONHandler(output, nil)
	if len(observers) > 0 {
		handler = slog.NewMultiHandler(append([]slog.Handler{handler}, observers...)...)
	}
	return slog.New(&outgoingHandler{handler: handler, filter: filter, dropped: new(atomic.Uint64)})
}

func (h *outgoingHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.handler.Enabled(ctx, level)
}

func (h *outgoingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return h.withScope(logScope{attrs: slices.Clone(attrs)})
}

func (h *outgoingHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return h.withScope(logScope{group: name})
}

func (h *outgoingHandler) withScope(scope logScope) slog.Handler {
	next := *h
	next.scopes = append(slices.Clone(h.scopes), scope)
	return &next
}

func (h *outgoingHandler) Handle(ctx context.Context, record slog.Record) error {
	// Resolve user-provided values before locking the filter.
	attrs := make([]slog.Attr, 0, record.NumAttrs())
	record.Attrs(func(attr slog.Attr) bool {
		attr.Value = resolveLogValue(attr.Value)
		attrs = append(attrs, attr)
		return true
	})
	scopes := slices.Clone(h.scopes)
	for i := range scopes {
		scopes[i].attrs = resolveLogAttrs(scopes[i].attrs)
	}

	var err error
	written := false
	h.filter.WithTextMask(func(mask func(string) string) {
		written = true
		if count := h.dropped.Swap(0); count != 0 {
			summary := slog.NewRecord(record.Time, slog.LevelWarn, "log_records_dropped", 0)
			summary.AddAttrs(slog.String("code", "credential_screening"), slog.Uint64("count", count))
			_ = h.handler.Handle(ctx, summary)
		}
		handler := h.handler
		screened := slog.NewRecord(record.Time, record.Level, mask(record.Message), record.PC)
		for _, scope := range scopes {
			if scope.group != "" {
				handler = handler.WithGroup(mask(scope.group))
			} else {
				handler = handler.WithAttrs(maskLogAttrs(scope.attrs, mask))
			}
		}
		screened.AddAttrs(maskLogAttrs(attrs, mask)...)
		err = handler.Handle(ctx, screened)
	})
	if !written {
		h.dropped.Add(1)
	}
	return err
}

func resolveLogAttrs(attrs []slog.Attr) []slog.Attr {
	resolved := slices.Clone(attrs)
	for i := range resolved {
		resolved[i].Value = resolveLogValue(resolved[i].Value)
	}
	return resolved
}

func resolveLogValue(value slog.Value) slog.Value {
	value = value.Resolve()
	switch value.Kind() {
	case slog.KindGroup:
		return slog.GroupValue(resolveLogAttrs(value.Group())...)
	case slog.KindTime:
		return slog.StringValue(value.Time().Format(time.RFC3339Nano))
	case slog.KindAny:
		return resolveJSONLogValue(value.Any())
	default:
		return value
	}
}

func resolveJSONLogValue(data any) (value slog.Value) {
	unavailable := slog.StringValue("[unavailable]")
	defer func() {
		if recover() != nil {
			value = unavailable
		}
	}()
	if err, ok := data.(error); ok {
		if _, marshals := data.(json.Marshaler); !marshals {
			return slog.StringValue(err.Error())
		}
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return unavailable
	}
	var decoded any
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if decoder.Decode(&decoded) != nil {
		return unavailable
	}
	return slog.AnyValue(decoded)
}

func maskLogAttrs(attrs []slog.Attr, mask func(string) string) []slog.Attr {
	for i := range attrs {
		attr := &attrs[i]
		attr.Key = mask(attr.Key)
		switch value := attr.Value; value.Kind() {
		case slog.KindString:
			attr.Value = slog.StringValue(mask(value.String()))
		case slog.KindGroup:
			attr.Value = slog.GroupValue(maskLogAttrs(value.Group(), mask)...)
		case slog.KindAny:
			attr.Value = slog.AnyValue(maskJSONValue(value.Any(), mask))
		}
	}
	return attrs
}

func maskJSONValue(value any, mask func(string) string) any {
	switch value := value.(type) {
	case string:
		return mask(value)
	case map[string]any:
		masked := make(map[string]any, len(value))
		for key, item := range value {
			masked[mask(key)] = maskJSONValue(item, mask)
		}
		return masked
	case []any:
		for i := range value {
			value[i] = maskJSONValue(value[i], mask)
		}
	}
	return value
}
