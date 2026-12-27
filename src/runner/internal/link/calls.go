package link

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/enroll"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/publish"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/testsource"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/transport"
)

// linkTokenHeader carries the connection token of the machine's current stream on a call beside
// the stream.
const linkTokenHeader = "Lgtm-Link-Token"

// Limits of the calls beside the stream, from revision 4.
const (
	// instructionsLimit holds the role instructions and the guardrail text of every level (stage
	// 2, part 10, rule 17).
	instructionsLimit = 53248
	// toolCallBudget is how long a tool call tries to reach the server. A call is held while the
	// server is away, so that a restart or an update of the server does not fail it.
	toolCallBudget = 10 * time.Minute
	callRetryFirst = 250 * time.Millisecond
	callRetryMost  = 2 * time.Second
)

var (
	// ErrCallRefused says that the server gave a final answer to a call beside the stream, or that
	// the runner would not send it. The error also holds the server's error, whose code
	// connect.CodeOf reads.
	ErrCallRefused = errors.New("link: the call was refused")
	// ErrCallUnavailable says that no current stream or no answer came before the call's time
	// ran out.
	ErrCallUnavailable = errors.New("link: the server could not be reached for the call")
)

// newCallLinkClient makes the runner of the calls beside the stream for one run. Tests replace it.
var newCallLinkClient = func(server enroll.Server) (linkv1connect.LinkServiceClient, func(), error) {
	httpClient, err := transport.NewHTTPClient(server.Address, server.CertificateKeySHA256)
	if err != nil {
		return nil, nil, err
	}
	client := linkv1connect.NewLinkServiceClient(httpClient, server.Address,
		connect.WithReadMaxBytes(linkMessageLimit), connect.WithSendMaxBytes(linkMessageLimit))
	return client, httpClient.CloseIdleConnections, nil
}

// attachmentPartLimit is the largest part of an attached file that ReadAttachment returns, and
// attachmentReadLimit the read limit of its reply, which leaves room for the message's own fields
// (stage 2, part 8). The other calls keep the limit of a message of the link.
const (
	attachmentPartLimit = 1 << 20
	attachmentReadLimit = attachmentPartLimit + 4<<10
)

// newAttachmentLinkClient makes the runner of ReadAttachment for one run, whose read limit takes a
// part of 1 MiB. Tests replace it.
var newAttachmentLinkClient = func(server enroll.Server) (linkv1connect.LinkServiceClient, func(), error) {
	httpClient, err := transport.NewHTTPClient(server.Address, server.CertificateKeySHA256)
	if err != nil {
		return nil, nil, err
	}
	client := linkv1connect.NewLinkServiceClient(httpClient, server.Address,
		connect.WithReadMaxBytes(attachmentReadLimit), connect.WithSendMaxBytes(linkMessageLimit))
	return client, httpClient.CloseIdleConnections, nil
}

// Calls is the caller of the calls beside the stream, GetStartInstructions and CallTool. The
// process makes one with NewCalls, gives it to Run through RunOptions.Calls, and gives it to the
// runner. A call presents the connection token of the machine's current stream. It waits while
// the machine has no current stream, and tries again on `unavailable` and after `unauthenticated`.
// Calls is safe for concurrent use.
type Calls struct {
	mu      sync.Mutex
	client  linkv1connect.LinkServiceClient
	runID   string
	filter  *OutgoingFilter
	token   string
	changed chan struct{}
	// waiters counts the calls that wait for a token, and wanted tells the run's stream that a
	// call started to wait. A machine approved on its live stream has no token until its next
	// Welcome, so that stream ends itself when a call needs one.
	waiters int
	wanted  chan struct{}
	// toolBudget bounds the tries of one CallTool. Tests shorten it.
	toolBudget time.Duration
	// attachments is the runner of ReadAttachment, with a read limit of its own.
	attachments linkv1connect.LinkServiceClient
}

// NewCalls returns a caller with no run bound. Its calls wait until Run binds a stream.
func NewCalls() *Calls {
	return &Calls{changed: make(chan struct{}), wanted: make(chan struct{}, 1), toolBudget: toolCallBudget}
}

// tokenWanted fires after a call started to wait for a token. It is nil on a nil caller.
func (c *Calls) tokenWanted() <-chan struct{} {
	if c == nil {
		return nil
	}
	return c.wanted
}

// waitingForToken says whether a call waits for a token now.
func (c *Calls) waitingForToken() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.waiters > 0
}

// bindRun gives the caller the runner, the run and the filter of one Run. The returned function
// unbinds them.
func (c *Calls) bindRun(server enroll.Server, runID string, filter *OutgoingFilter) func() {
	if c == nil {
		return func() {}
	}
	client, retire, err := newCallLinkClient(server)
	if err != nil {
		// Every call waits and then reports the server unavailable, as during an outage.
		client, retire = nil, nil
	}
	attachments, retireAttachments, err := newAttachmentLinkClient(server)
	if err != nil {
		// ReadAttachment waits and then reports the server unavailable.
		attachments, retireAttachments = nil, nil
	}
	c.mu.Lock()
	c.client, c.runID, c.filter, c.token = client, runID, filter, ""
	c.attachments = attachments
	c.wakeLocked()
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		c.client, c.token, c.attachments = nil, "", nil
		c.wakeLocked()
		c.mu.Unlock()
		if retire != nil {
			retire()
		}
		if retireAttachments != nil {
			retireAttachments()
		}
	}
}

// setToken records the connection token of a stream that became current. An empty token, of a
// machine that waits for approval, opens no call.
func (c *Calls) setToken(token string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != token {
		c.token = token
		c.wakeLocked()
	}
}

// dropToken forgets a token whose stream ended, or that the server refused.
func (c *Calls) dropToken(token string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if token != "" && c.token == token {
		c.token = ""
		c.wakeLocked()
	}
}

func (c *Calls) wakeLocked() {
	close(c.changed)
	c.changed = make(chan struct{})
}

// GetStartInstructions returns the composed role instructions of one start. It tries until ctx
// ends; the runner bounds it by the start's 120 seconds. Checking the text's SHA-256 is the
// runner's work.
func (c *Calls) GetStartInstructions(ctx context.Context, agentID, startID string) (string, error) {
	request := &linkv1.GetStartInstructionsRequest{AgentId: agentID, StartId: startID}
	if !validLinkCommandID(agentID) || !validLinkCommandID(startID) {
		return "", fmt.Errorf("%w: the agent or the start is not a canonical identifier", ErrCallRefused)
	}
	response, err := call(ctx, c, request, func(ctx context.Context, client linkv1connect.LinkServiceClient, request *connect.Request[linkv1.GetStartInstructionsRequest]) (*connect.Response[linkv1.GetStartInstructionsResponse], error) {
		return client.GetStartInstructions(ctx, request)
	})
	if err != nil {
		return "", err
	}
	text := response.GetText()
	if len(text) > instructionsLimit || !utf8.ValidString(text) {
		return "", fmt.Errorf("%w: the instructions break their limit", ErrCallRefused)
	}
	return text, nil
}

// CallTool runs one tool call through the server. It fills an empty run identifier with this run's
// and an empty call identifier with a new version 7 UUID, which every try keeps, so that the
// server's receipt answers a repeated try with its first reply. It tries for at most 10 minutes,
// or until ctx ends. Browser actions have no receipt and are sent only once.
// A tool's own refusal is a reply and not an error.
func (c *Calls) CallTool(ctx context.Context, request *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	if c == nil || request == nil {
		return nil, fmt.Errorf("%w: no call", ErrCallRefused)
	}
	request = proto.CloneOf(request)
	if request.GetCallId() == "" {
		request.CallId = newRunIdentity(0).id
	}
	if request.GetRunId() == "" {
		c.mu.Lock()
		request.RunId = c.runID
		c.mu.Unlock()
	}
	if !validLinkCommandID(request.GetAgentId()) || !validLinkCommandID(request.GetStartId()) ||
		!validLinkCommandID(request.GetCallId()) || request.GetTool() == nil {
		return nil, fmt.Errorf("%w: the call breaks a value rule", ErrCallRefused)
	}
	ctx, cancel := context.WithTimeout(ctx, c.toolBudget)
	defer cancel()
	response, err := call(ctx, c, request, func(ctx context.Context, client linkv1connect.LinkServiceClient, request *connect.Request[linkv1.CallToolRequest]) (*connect.Response[linkv1.CallToolResponse], error) {
		reply, err := client.CallTool(ctx, request)
		if err != nil && (request.Msg.GetBrowserTab() != nil || len(request.Msg.GetReadDesignRecord().GetClicks()) > 0) {
			// The tab or preview may already have acted. Never retry a lost response.
			return nil, errors.Join(ErrCallRefused, err)
		}
		return reply, err
	})
	if err != nil {
		return nil, err
	}
	if response.GetResult() == nil {
		return nil, fmt.Errorf("%w: the reply holds no result", ErrCallRefused)
	}
	return response, nil
}

// ReadAttachment reads a part of a file that the owner attached to a message of the start: the bytes
// from offset, at most 1 MiB, and the whole size (stage 2, part 8). It tries until ctx ends; the
// link bounds it by the expiry of the message's command. Checking the file is the runner's work
// (runner.FetchMessageFiles).
func (c *Calls) ReadAttachment(ctx context.Context, agentID, startID, attachmentID string, offset uint64) (*linkv1.ReadAttachmentResponse, error) {
	if c == nil || !validLinkCommandID(agentID) || !validLinkCommandID(startID) || !validLinkCommandID(attachmentID) {
		return nil, fmt.Errorf("%w: the agent, the start or the attachment is not a canonical identifier", ErrCallRefused)
	}
	message := &linkv1.ReadAttachmentRequest{AgentId: agentID, StartId: startID, AttachmentId: attachmentID, Offset: offset}
	if err := c.screen(message); err != nil {
		return nil, err
	}
	var result *linkv1.ReadAttachmentResponse
	err := c.withToken(ctx, func(ctx context.Context, _ linkv1connect.LinkServiceClient, token string) error {
		c.mu.Lock()
		client := c.attachments
		c.mu.Unlock()
		if client == nil {
			return connect.NewError(connect.CodeUnavailable, errors.New("no client of attachments"))
		}
		request := connect.NewRequest(message)
		request.Header().Set(linkTokenHeader, token)
		response, err := client.ReadAttachment(ctx, request)
		if err != nil {
			return err
		}
		result = response.Msg
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(result.GetData()) > attachmentPartLimit {
		return nil, fmt.Errorf("%w: the part is larger than 1 MiB", ErrCallRefused)
	}
	return result, nil
}

// Bounds of the replies of GetStartFiles and GetStartSecrets (stage 2, part 10, rules 15b and 23).
const (
	startFilesPageLimit = 256 << 10
	startSecretsLimit   = 64
)

// GetStartFiles returns one page of the agent files of a start (stage 2, part 10, rule 23). A page
// holds whole files of at most 256 KiB together, so the reply goes through the runner of
// ReadAttachment, whose read limit takes it. It tries until ctx ends; the agent supervisor bounds it by the
// start's 120 seconds. Checking the files and their hash is the agent supervisor's work.
func (c *Calls) GetStartFiles(ctx context.Context, request *linkv1.GetStartFilesRequest) (*linkv1.GetStartFilesResponse, error) {
	if c == nil || !validLinkCommandID(request.GetAgentId()) || !validLinkCommandID(request.GetStartId()) {
		return nil, fmt.Errorf("%w: the agent or the start is not a canonical identifier", ErrCallRefused)
	}
	message := &linkv1.GetStartFilesRequest{AgentId: request.GetAgentId(), StartId: request.GetStartId(), Page: request.GetPage()}
	if err := c.screen(message); err != nil {
		return nil, err
	}
	var result *linkv1.GetStartFilesResponse
	err := c.withToken(ctx, func(ctx context.Context, _ linkv1connect.LinkServiceClient, token string) error {
		c.mu.Lock()
		client := c.attachments
		c.mu.Unlock()
		if client == nil {
			return connect.NewError(connect.CodeUnavailable, errors.New("no client of large replies"))
		}
		call := connect.NewRequest(message)
		call.Header().Set(linkTokenHeader, token)
		response, err := client.GetStartFiles(ctx, call)
		if err != nil {
			return err
		}
		result = response.Msg
		return nil
	})
	if err != nil {
		return nil, err
	}
	size := 0
	for _, file := range result.GetFiles() {
		size += len(file.GetContent())
	}
	if size > startFilesPageLimit || result.GetPages() == 0 {
		return nil, fmt.Errorf("%w: the page breaks its limit", ErrCallRefused)
	}
	return result, nil
}

// GetStartSecrets returns the values of the secrets of the current start (stage 2, part 10, rule
// 15e). The reply holds secrets: it is never stored or logged, and the caller has the output filter
// learn every value before it uses one. Checking the names and the values is the runner's work.
func (c *Calls) GetStartSecrets(ctx context.Context, request *linkv1.GetStartSecretsRequest) (*linkv1.GetStartSecretsResponse, error) {
	if !validLinkCommandID(request.GetAgentId()) || !validLinkCommandID(request.GetStartId()) {
		return nil, fmt.Errorf("%w: the agent or the start is not a canonical identifier", ErrCallRefused)
	}
	message := &linkv1.GetStartSecretsRequest{AgentId: request.GetAgentId(), StartId: request.GetStartId()}
	response, err := call(ctx, c, message, func(ctx context.Context, client linkv1connect.LinkServiceClient, request *connect.Request[linkv1.GetStartSecretsRequest]) (*connect.Response[linkv1.GetStartSecretsResponse], error) {
		return client.GetStartSecrets(ctx, request)
	})
	if err != nil {
		return nil, err
	}
	if len(response.GetSecrets()) > startSecretsLimit {
		return nil, fmt.Errorf("%w: the reply holds more than 64 secrets", ErrCallRefused)
	}
	return response, nil
}

// LocalModelKey uses the authenticated, unlogged sign-in channel.
func (c *Calls) LocalModelKey(ctx context.Context, base string) (string, error) {
	response, err := call(ctx, c, &linkv1.GetSignInRequest{LocalModelUrl: base}, func(ctx context.Context, client linkv1connect.LinkServiceClient, request *connect.Request[linkv1.GetSignInRequest]) (*connect.Response[linkv1.GetSignInResponse], error) {
		return client.GetSignIn(ctx, request)
	})
	if err != nil {
		return "", err
	}
	return response.GetApiKey(), nil
}

// GetSignIn fetches the secret of a sign-in for a start or a description of this machine (stage 2,
// part 6, rule 15). It tries until ctx ends; the runner bounds it by the start's 120 seconds. The
// reply holds a secret: it is never stored or logged, and the caller registers it with the
// output filter before it uses it. Checking the material is the runner's work.
func (c *Calls) GetSignIn(ctx context.Context, signInID string) (*linkv1.GetSignInResponse, error) {
	if !validCommandID(signInID) {
		return nil, fmt.Errorf("%w: the sign-in is not a canonical identifier", ErrCallRefused)
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	request := &linkv1.GetSignInRequest{SignInId: signInID, RenewalId: hex.EncodeToString(nonce[:])}
	delay := 250 * time.Millisecond
	for {
		response, err := call(ctx, c, request, func(ctx context.Context, client linkv1connect.LinkServiceClient, request *connect.Request[linkv1.GetSignInRequest]) (*connect.Response[linkv1.GetSignInResponse], error) {
			return client.GetSignIn(ctx, request)
		})
		if err != nil {
			return nil, err
		}
		if !response.GetRenewalPending() {
			if response.GetMaterial() == nil || response.GetRenewalId() != "" && response.GetRenewalId() != request.RenewalId {
				return nil, fmt.Errorf("%w: invalid sign-in reply", ErrCallRefused)
			}
			return response, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
		delay = min(2*time.Second, delay*2)
	}
}

// GetPushToken fetches credentials for one push using the current stream's token. The caller
// keeps the reply in memory and uses it before the stated expiry.
func (c *Calls) GetPushToken(ctx context.Context, folderID string) (*linkv1.GetPushTokenResponse, error) {
	return c.getPushToken(ctx, &linkv1.GetPushTokenRequest{FolderId: folderID})
}

// GetRemotePushToken binds a credential delivery to the accepted Git remote operation.
func (c *Calls) GetRemotePushToken(ctx context.Context, folderID, operationID string) (*linkv1.GetPushTokenResponse, error) {
	if !validLinkCommandID(operationID) {
		return nil, fmt.Errorf("%w: the operation is not a canonical identifier", ErrCallRefused)
	}
	return c.getPushToken(ctx, &linkv1.GetPushTokenRequest{FolderId: folderID, GitRemoteOperationId: operationID})
}

// GetClonePushToken asks for the credentials of a running CloneRepository, as the owner decided on
// 2026-12-07. The request names the clone's operation and no folder, because the folder does not
// exist yet. A reply with a token needs no identity, because a clone makes no commit.
func (c *Calls) GetClonePushToken(ctx context.Context, operationID string) (*linkv1.GetPushTokenResponse, error) {
	if !validLinkCommandID(operationID) {
		return nil, fmt.Errorf("%w: the operation is not a canonical identifier", ErrCallRefused)
	}
	return c.getPushToken(ctx, &linkv1.GetPushTokenRequest{CloneOperationId: operationID})
}

func (c *Calls) getCreationToken(ctx context.Context, operation string) (*linkv1.GetPushTokenResponse, error) {
	if !validLinkCommandID(operation) {
		return nil, ErrCallRefused
	}
	return c.getPushToken(ctx, &linkv1.GetPushTokenRequest{CreationOperationId: operation})
}

func (c *Calls) getPushToken(ctx context.Context, request *linkv1.GetPushTokenRequest) (*linkv1.GetPushTokenResponse, error) {
	clone := request.GetCloneOperationId() != "" || request.GetCreationOperationId() != ""
	if clone && request.GetFolderId() != "" || !clone && !validCommandID(request.GetFolderId()) {
		return nil, fmt.Errorf("%w: the folder is not a canonical identifier", ErrCallRefused)
	}
	response, err := call(ctx, c, request, func(ctx context.Context, client linkv1connect.LinkServiceClient, request *connect.Request[linkv1.GetPushTokenRequest]) (*connect.Response[linkv1.GetPushTokenResponse], error) {
		return client.GetPushToken(ctx, request)
	})
	if err != nil {
		return nil, err
	}
	token, expiry := response.GetToken(), response.GetExpiresAt()
	if response.GetMachineCredentials() && token == "" && expiry == nil &&
		(response.GetPushPath() == linkv1.PushPath_PUSH_PATH_UNSPECIFIED ||
			response.GetPushPath() == linkv1.PushPath_PUSH_PATH_GIT) {
		return response, nil
	}
	now := time.Now()
	if response.GetMachineCredentials() || token == "" || len(token) > 8192 ||
		strings.ContainsFunc(token, func(r rune) bool { return r < '!' || r > '~' }) ||
		!expiry.IsValid() || !expiry.AsTime().After(now) || expiry.AsTime().After(now.Add(time.Hour)) ||
		!clone && !folders.ValidIdentity(response.GetIdentity()) {
		return nil, fmt.Errorf("%w: the push credentials break a value rule", ErrCallRefused)
	}
	c.mu.Lock()
	filter := c.filter
	c.mu.Unlock()
	filter.AddSecrets(token, publish.BasicSecret(token))
	return response, nil
}

// PutSignIn stores a sign-in that a sign-in attempt of this machine read (stage 2, part 6, rules 64
// and 66). It tries until ctx ends; the attempt bounds it. The request holds a secret, which the
// output filter knows already, so the request skips the filter's screening; it is never stored or
// logged.
func (c *Calls) PutSignIn(ctx context.Context, request *linkv1.PutSignInRequest) (*linkv1.PutSignInResponse, error) {
	if !validPutSignIn(request) {
		return nil, fmt.Errorf("%w: the sign-in breaks a value rule", ErrCallRefused)
	}
	return call(ctx, c, request, func(ctx context.Context, client linkv1connect.LinkServiceClient, request *connect.Request[linkv1.PutSignInRequest]) (*connect.Response[linkv1.PutSignInResponse], error) {
		return client.PutSignIn(ctx, request)
	})
}

// validPutSignIn checks PutSignIn's bounds: a sign-in, an optional attempt, and exactly one document,
// a bounded native or registry session document, or a Claude Code token.
func validPutSignIn(request *linkv1.PutSignInRequest) bool {
	if request == nil || !validCommandID(request.GetSignInId()) ||
		request.AttemptId != nil && !validCommandID(request.GetAttemptId()) {
		return false
	}
	switch document := request.GetDocument().(type) {
	case *linkv1.PutSignInRequest_VerifiedRevision:
		return request.AttemptId != nil && document.VerifiedRevision > 0
	case *linkv1.PutSignInRequest_SessionDocument:
		return registryhome.ValidSessionSize(document.SessionDocument)
	case *linkv1.PutSignInRequest_ClaudeToken:
		return validSignInToken(document.ClaudeToken)
	default:
		return false
	}
}

// validSignInToken accepts one to 4,096 bytes of printable ASCII without spaces.
func validSignInToken(token string) bool {
	if token == "" || len(token) > 4096 {
		return false
	}
	for i := range len(token) {
		if token[i] < 0x21 || token[i] > 0x7e {
			return false
		}
	}
	return true
}

// HasTestSource asks whether the server holds a packed source (stage 2, part 11, rule 19). It tries
// until ctx ends.
func (c *Calls) HasTestSource(ctx context.Context, request *linkv1.HasTestSourceRequest) (*linkv1.HasTestSourceResponse, error) {
	if c == nil || !validSourceHeader(request.GetHeader()) {
		return nil, fmt.Errorf("%w: the source's header breaks a value rule", ErrCallRefused)
	}
	return call(ctx, c, request, func(ctx context.Context, client linkv1connect.LinkServiceClient, request *connect.Request[linkv1.HasTestSourceRequest]) (*connect.Response[linkv1.HasTestSourceResponse], error) {
		return client.HasTestSource(ctx, request)
	})
}

// PutTestSource sends a packed source: the header, then the pieces of what open returns, of at
// most 32 KiB each, in order (rule 19). Each try opens the source again from its start. It tries
// until ctx ends. The pieces are the repository's files and do not pass the outgoing filter; the
// header does.
func (c *Calls) PutTestSource(ctx context.Context, header *linkv1.TestSourceHeader, open func() (io.ReadCloser, error)) (*linkv1.PutTestSourceResponse, error) {
	if c == nil || open == nil || !validSourceHeader(header) {
		return nil, fmt.Errorf("%w: the source's header breaks a value rule", ErrCallRefused)
	}
	first := &linkv1.PutTestSourceRequest{Part: &linkv1.PutTestSourceRequest_Header{Header: header}}
	if err := c.screen(first); err != nil {
		return nil, err
	}
	var result *linkv1.PutTestSourceResponse
	err := c.withToken(ctx, func(ctx context.Context, client linkv1connect.LinkServiceClient, token string) error {
		source, err := open()
		if err != nil {
			return fmt.Errorf("%w: the source could not be read: %w", ErrCallRefused, err)
		}
		defer source.Close()
		stream := client.PutTestSource(ctx)
		stream.RequestHeader().Set(linkTokenHeader, token)
		sendErr := stream.Send(first)
		var readErr error
		if sendErr == nil {
			sent := uint64(0)
			sendErr = testsource.Chunks(source, func(piece []byte) error {
				sent += uint64(len(piece))
				if sent > header.GetSizeBytes() {
					readErr = errors.New("the source is longer than its header says")
					return readErr
				}
				return stream.Send(&linkv1.PutTestSourceRequest{Part: &linkv1.PutTestSourceRequest_Data{Data: piece}})
			})
			if sendErr != nil && !errors.Is(sendErr, io.EOF) && readErr == nil {
				// A send fails with io.EOF when the server ended the stream; another error is a read.
				readErr = sendErr
			}
		}
		response, err := stream.CloseAndReceive()
		switch {
		case readErr != nil:
			return fmt.Errorf("%w: %w", ErrCallRefused, readErr)
		case err != nil:
			return err
		}
		result = response.Msg
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// GetTestSource fetches the source of a job into out (rule 21). The first frame is the header,
// whose tree must be treeID, and the data that follows must match its size and SHA-256. It tries
// again while nothing was written to out; a stream that breaks later is ErrCallUnavailable, and
// the caller starts again with an empty out. It tries until ctx ends.
func (c *Calls) GetTestSource(ctx context.Context, jobID, treeID string, out io.Writer) (*linkv1.TestSourceHeader, error) {
	if c == nil || out == nil || !validLinkCommandID(jobID) || !validTreeID(treeID) {
		return nil, fmt.Errorf("%w: the job or the tree breaks a value rule", ErrCallRefused)
	}
	message := &linkv1.GetTestSourceRequest{JobId: jobID, TreeId: treeID}
	if err := c.screen(message); err != nil {
		return nil, err
	}
	var header *linkv1.TestSourceHeader
	err := c.withToken(ctx, func(ctx context.Context, client linkv1connect.LinkServiceClient, token string) error {
		request := connect.NewRequest(message)
		request.Header().Set(linkTokenHeader, token)
		stream, err := client.GetTestSource(ctx, request)
		if err != nil {
			return err
		}
		defer stream.Close()
		header = nil
		digest := sha256.New()
		var received uint64
		for stream.Receive() {
			switch part := stream.Msg().GetPart().(type) {
			case *linkv1.GetTestSourceResponse_Header:
				if header != nil || !validSourceHeader(part.Header) || part.Header.GetTreeId() != treeID {
					return fmt.Errorf("%w: the source's header breaks a value rule", ErrCallRefused)
				}
				header = part.Header
			case *linkv1.GetTestSourceResponse_Data:
				data := part.Data
				if header == nil || len(data) == 0 || len(data) > testsource.ChunkBytes ||
					received+uint64(len(data)) > header.GetSizeBytes() {
					return fmt.Errorf("%w: a piece of the source breaks a value rule", ErrCallRefused)
				}
				if _, err := out.Write(data); err != nil {
					return fmt.Errorf("%w: the source could not be written: %w", ErrCallRefused, err)
				}
				digest.Write(data)
				received += uint64(len(data))
			default:
				return fmt.Errorf("%w: a frame of the source holds nothing", ErrCallRefused)
			}
		}
		if err := stream.Err(); err != nil {
			if received > 0 {
				return fmt.Errorf("%w: %w", errStreamCut, err)
			}
			return err
		}
		if header == nil || received != header.GetSizeBytes() || !bytes.Equal(digest.Sum(nil), header.GetSha256()) {
			return fmt.Errorf("%w: the source does not match its size or SHA-256", ErrCallRefused)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return header, nil
}

// validSourceHeader checks the header of a source: an owner, a tree, a size of at most 256 MiB and
// a SHA-256 of 32 bytes.
func validSourceHeader(header *linkv1.TestSourceHeader) bool {
	if header == nil || !validTreeID(header.GetTreeId()) || header.GetSizeBytes() == 0 ||
		header.GetSizeBytes() > testsource.MaxSourceBytes || len(header.GetSha256()) != sha256.Size {
		return false
	}
	switch owner := header.GetOwner().(type) {
	case *linkv1.TestSourceHeader_Agent:
		return validLinkCommandID(owner.Agent.GetAgentId()) && validLinkCommandID(owner.Agent.GetStartId())
	case *linkv1.TestSourceHeader_RunId:
		return validLinkCommandID(owner.RunId)
	default:
		return false
	}
}

// validTreeID says whether id is a tree identifier: 40 or 64 lowercase hexadecimal characters.
func validTreeID(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// call sends one request with the current token until a final answer or the end of ctx.
func call[Req, Res any, Message interface {
	*Req
	proto.Message
}](ctx context.Context, c *Calls, message Message,
	send func(context.Context, linkv1connect.LinkServiceClient, *connect.Request[Req]) (*connect.Response[Res], error),
) (*Res, error) {
	var zero *Res
	if c == nil {
		return zero, fmt.Errorf("%w: no caller", ErrCallRefused)
	}
	if proto.Size(message) > linkMessageLimit {
		return zero, fmt.Errorf("%w: %w", ErrCallRefused, agents.ErrToolLinkLimit)
	}
	if err := c.screen(message); err != nil {
		return zero, err
	}
	var result *Res
	err := c.withToken(ctx, func(ctx context.Context, client linkv1connect.LinkServiceClient, token string) error {
		request := connect.NewRequest((*Req)(message))
		request.Header().Set(linkTokenHeader, token)
		response, err := send(ctx, client, request)
		if err != nil {
			return err
		}
		result = response.Msg
		return nil
	})
	if err != nil {
		return zero, err
	}
	return result, nil
}

// errStreamCut says that a streamed call broke after it delivered a part of its data, so that it
// cannot be tried again from where it stopped. The caller sees ErrCallUnavailable.
var errStreamCut = errors.New("link: the stream broke after it began")

// withToken runs attempt with the runner and the current token until a final answer or the end
// of ctx. It waits while the machine has no current stream, and tries again on `unavailable` and
// after `unauthenticated`. An error of attempt that already says ErrCallRefused is final as it is.
func (c *Calls) withToken(ctx context.Context, attempt func(context.Context, linkv1connect.LinkServiceClient, string) error) error {
	delay := callRetryFirst
	var last error
	for {
		c.mu.Lock()
		client, token, changed := c.client, c.token, c.changed
		waiting := client == nil || token == ""
		if waiting {
			c.waiters++
		}
		c.mu.Unlock()
		if waiting {
			// No token: wait for the next Welcome.
			select {
			case c.wanted <- struct{}{}:
			default:
			}
			select {
			case <-changed:
			case <-ctx.Done():
			}
			c.mu.Lock()
			c.waiters--
			c.mu.Unlock()
			if ctx.Err() != nil {
				return errors.Join(ErrCallUnavailable, last, ctx.Err())
			}
			continue
		}
		err := attempt(ctx, client, token)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return errors.Join(ErrCallUnavailable, err, ctx.Err())
		}
		switch {
		case errors.Is(err, ErrCallRefused):
			return err
		case errors.Is(err, errStreamCut):
			return errors.Join(ErrCallUnavailable, err)
		}
		last = err
		switch connect.CodeOf(err) {
		case connect.CodeUnauthenticated:
			// The token is not the current stream's. Wait for the next Welcome.
			c.dropToken(token)
			continue
		case connect.CodeUnavailable:
		default:
			return fmt.Errorf("%w: %w", ErrCallRefused, err)
		}
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-changed:
			timer.Stop()
		case <-ctx.Done():
			timer.Stop()
			return errors.Join(ErrCallUnavailable, last, ctx.Err())
		}
		delay = min(2*delay, callRetryMost)
	}
}

// screen refuses a call that holds a value the outgoing filter knows as a secret. A tool call
// carries an agent's words to the server, and the filter keeps secrets on the machine.
func (c *Calls) screen(message proto.Message) error {
	if _, secret := message.(*linkv1.PutSignInRequest); secret {
		// PutSignIn carries a sign-in to the server on purpose (PutSignIn).
		return nil
	}
	c.mu.Lock()
	filter := c.filter
	c.mu.Unlock()
	if filter == nil {
		return nil
	}
	if err := filter.Refresh(); err != nil {
		return fmt.Errorf("%w: %w: %w", ErrCallRefused, agents.ErrToolFilterUnavailable, err)
	}
	unlock := filter.lockSecrets()
	defer unlock()
	if !filter.reportTextSafe(message.ProtoReflect()) {
		return fmt.Errorf("%w: %w", ErrCallRefused, agents.ErrToolFilterBlocked)
	}
	return nil
}

// startInstructions offers GetStartInstructions to the runner in the shape of its interface
// runner.StartInstructions. The error keeps the server's code, which the runner reads to tell a
// final refusal from one that another attempt can change.
type startInstructions struct{ calls *Calls }

func (s startInstructions) GetStartInstructions(ctx context.Context, request *linkv1.GetStartInstructionsRequest) (*linkv1.GetStartInstructionsResponse, error) {
	text, err := s.calls.GetStartInstructions(ctx, request.GetAgentId(), request.GetStartId())
	if err != nil {
		return nil, err
	}
	return &linkv1.GetStartInstructionsResponse{Text: text}, nil
}
