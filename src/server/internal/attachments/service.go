// Package attachments keeps the files that the owner attaches to a message of an agent: the upload
// in parts from the page, the type found from the bytes, the limits, the sweep of unsent uploads,
// and the reads of the page and of the agent's machine. Stage 2, part 8.
//
// The upload is parsed by the Connect and Protocol Buffers decoders of the contract. No parser of
// multipart forms is added, which is the choice of a parsing library that the safety requirements
// of 2026-11-14 ask to write down. An upload lives in PostgreSQL only. Nothing runs an upload or
// unpacks an archive.
package attachments

import (
	"context"
	"encoding/binary"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// attachmentID is a version 7 universally unique identifier, the form of every identifier here.
var attachmentID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// Service implements the generated AttachmentService and answers the machine's ReadAttachment.
type Service struct {
	store  *store.Store
	limits Limits
}

var _ lgtmv1connect.AttachmentServiceHandler = (*Service)(nil)

// NewService returns the Attachments service.
func NewService(s *store.Store, limits Limits) *Service {
	if limits.Unsent <= 0 {
		limits.Unsent = unsentLifetime
	}
	if limits.Sweep <= 0 {
		limits.Sweep = sweepInterval
	}
	return &Service{store: s, limits: limits}
}

// CreateAttachment makes an empty attachment for an agent. It requires Lgtm-Request-Key.
func (s *Service) CreateAttachment(ctx context.Context, req *connect.Request[webv1.CreateAttachmentRequest]) (*connect.Response[webv1.CreateAttachmentResponse], error) {
	if err := requireSession(ctx); err != nil {
		return nil, err
	}
	msg := req.Msg
	name, ok := MaskName(msg.GetName())
	declared := msg.GetDeclaredMediaType()
	if !ok || !attachmentID.MatchString(msg.GetAgentId()) || msg.GetSize() == 0 ||
		len(declared) > declaredTypeLimit || !utf8.ValidString(declared) || strings.ContainsRune(declared, 0) ||
		(msg.ResizedFromBytes != nil && msg.GetResizedFromBytes() == 0) {
		return nil, invalidBody()
	}
	if msg.GetSize() > FileLimit {
		return nil, tooLarge(name)
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	}
	fields := []string{msg.GetAgentId(), name, strconv.FormatUint(msg.GetSize(), 10), declared, ""}
	if msg.ResizedFromBytes != nil {
		fields[4] = strconv.FormatUint(msg.GetResizedFromBytes(), 10)
	}
	var fingerprint []byte
	for _, field := range fields {
		fingerprint = binary.BigEndian.AppendUint64(fingerprint, uint64(len(field)))
		fingerprint = append(fingerprint, field...)
	}
	const version = 1
	receipt := store.Request{
		Key: keys[0], Caller: "owner", Procedure: lgtmv1connect.AttachmentServiceCreateAttachmentProcedure,
		ReceiptSafe: true, FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		id, err := create(ctx, tx, newUpload{
			agentID: msg.GetAgentId(), name: name, declared: declared, size: msg.GetSize(), resizedFrom: msg.ResizedFromBytes,
		})
		if err != nil {
			return nil, err
		}
		return proto.Marshal(&webv1.CreateAttachmentResponse{AttachmentId: id, PartSize: PartSize})
	})
	if err != nil {
		return nil, publicError(err)
	}
	response := new(webv1.CreateAttachmentResponse)
	if err := proto.Unmarshal(reply, response); err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New(sentenceInternal))
	}
	return connect.NewResponse(response), nil
}

// PutAttachmentPart stores one part of an upload. It takes no request key, because a part is
// idempotent by its offset.
func (s *Service) PutAttachmentPart(ctx context.Context, req *connect.Request[webv1.PutAttachmentPartRequest]) (*connect.Response[webv1.PutAttachmentPartResponse], error) {
	if err := requireSession(ctx); err != nil {
		return nil, err
	}
	msg := req.Msg
	if !attachmentID.MatchString(msg.GetAttachmentId()) || len(msg.GetData()) == 0 || len(msg.GetData()) > PartSize ||
		msg.GetOffset() > FileLimit {
		return nil, invalidBody()
	}
	response := new(webv1.PutAttachmentPartResponse)
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		received, attachment, err := putPart(ctx, tx, msg.GetAttachmentId(), msg.GetOffset(), msg.GetData())
		response.Received, response.Attachment = received, attachment
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(response), nil
}

// ReadAttachmentPart reads at most one part of a finished upload. The page receives bytes inside a
// Protocol Buffers message, so no header of the server can make a browser run them.
func (s *Service) ReadAttachmentPart(ctx context.Context, req *connect.Request[webv1.ReadAttachmentPartRequest]) (*connect.Response[webv1.ReadAttachmentPartResponse], error) {
	if err := requireSession(ctx); err != nil {
		return nil, err
	}
	msg := req.Msg
	if !attachmentID.MatchString(msg.GetAttachmentId()) {
		return nil, invalidBody()
	}
	response := new(webv1.ReadAttachmentPartResponse)
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		u, err := scanUpload(tx.QueryRow(ctx, "SELECT "+uploadColumns+" FROM attachments WHERE id = $1", msg.GetAttachmentId()))
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !u.complete()) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		data, err := readRange(ctx, tx, u, msg.GetOffset())
		response.Data, response.Size, response.MediaType = data, uint64(u.size), *u.mediaType
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(response), nil
}

// ReadForMachine answers the machine's ReadAttachment in the link's write. It serves only an
// attachment that a Prompt or Steer of the same agent and start named, for the agent's machine.
func (s *Service) ReadForMachine(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.ReadAttachmentRequest) (*linkv1.ReadAttachmentResponse, error) {
	if !attachmentID.MatchString(req.GetAttachmentId()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New(sentenceInvalid))
	}
	u, err := scanUpload(tx.QueryRow(ctx, "SELECT "+qualified(uploadColumns, "a")+`
FROM attachments a JOIN agents g ON g.id = a.agent_id
WHERE a.id = $1 AND a.agent_id = $2 AND a.sent_start_id = $3 AND g.machine_id = $4`,
		req.GetAttachmentId(), req.GetAgentId(), req.GetStartId(), machineID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, connect.NewError(connect.CodeNotFound, errNotFound)
	}
	if err != nil {
		return nil, err
	}
	data, err := readRange(ctx, tx, u, req.GetOffset())
	if errors.Is(err, errOutOfRange) {
		return nil, connect.NewError(connect.CodeOutOfRange, errOutOfRange)
	}
	if err != nil {
		return nil, err
	}
	return &linkv1.ReadAttachmentResponse{Data: data, Size: uint64(u.size)}, nil
}

// qualified prefixes each column of a list with a table's alias.
func qualified(columns, alias string) string {
	parts := strings.Split(columns, ", ")
	for i, part := range parts {
		parts[i] = alias + "." + part
	}
	return strings.Join(parts, ", ")
}

func requireSession(ctx context.Context) error {
	if _, ok := api.SessionVerifier(ctx); !ok {
		return connect.NewError(connect.CodeUnauthenticated, errors.New(sentenceSignIn))
	}
	return nil
}

func invalidBody() error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(sentenceInvalid))
}

// publicError turns an error of a call into its refusal.
func publicError(err error) error {
	if refusal := Refusal(err); refusal != nil {
		return refusal
	}
	switch {
	case errors.Is(err, store.ErrInvalidRequestKey):
		return connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, store.ErrRequestKeyConflict)
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, store.ErrRequestFingerprintUnavailable)
	}
	if public := publicerr.Of(err); public != nil {
		return public
	}
	return connect.NewError(connect.CodeInternal, errors.New(sentenceInternal))
}
