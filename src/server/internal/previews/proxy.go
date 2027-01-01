package previews

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The limits of a passed request, from the design of part 9.
const (
	// maxRequestBody is the most bytes of a request's body.
	maxRequestBody = 8 << 20
	// maxResponseBody is the most bytes of a response's body.
	maxResponseBody = 64 << 20
	// maxTargetBytes is the longest request target.
	maxTargetBytes = 8 << 10
	// maxHeaders is the most headers of a request or a response, and maxHeaderBytes the longest
	// name and value of one.
	maxHeaders     = 100
	maxHeaderBytes = 8 << 10
)

// The fixed sentences of a frame's answer when its request cannot reach the product.
const (
	sentenceBodyTooLarge   = "The request body is larger than 8 MiB."
	sentenceTargetTooLong  = "The request address is longer than 8 KiB."
	sentenceHeadersTooMany = "The request has too many or too long headers."
	sentenceUnreachable    = "The preview did not answer."
	sentenceBadAnswer      = "The preview's answer could not be passed on."
)

// hopHeaders are the headers that name one connection, which are never passed on.
var hopHeaders = []string{
	"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Proxy-Connection",
	"Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

// removeHopHeaders removes the hop headers and every header that Connection names.
func removeHopHeaders(header http.Header) {
	for _, line := range header.Values("Connection") {
		for name := range strings.SplitSeq(line, ",") {
			if name = strings.TrimSpace(name); name != "" {
				header.Del(name)
			}
		}
	}
	for _, name := range hopHeaders {
		header.Del(name)
	}
}

// plain answers a frame's request with a status and a sentence.
func plain(w http.ResponseWriter, status int, sentence string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, sentence+"\n")
}

// proxy passes each request of a preview's frame to the preview's machine as HttpExchange. The
// display listener has checked the frame's key and removed the website's cookies.
func (s *Service) proxy(id string) http.Handler {
	return s.boundProxy(id, nil)
}

func (s *Service) boundProxy(id string, allow func(context.Context, *store.ReadTx) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rec record
		err := s.options.Store.Read(r.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			if allow != nil && (r.Method != http.MethodGet || !allow(ctx, tx)) {
				return errNotRunning
			}
			var err error
			rec, err = readRecord(ctx, tx, id, false)
			if rec.private && allow == nil {
				return errNotRunning
			}
			if err != nil {
				return err
			}
			return checkRoles(ctx, tx, rec.machineID, rec.command != "")
		})
		if err != nil || rec.state != stateRunning || s.machines == nil {
			plain(w, http.StatusBadGateway, errNotRunning.Error())
			return
		}
		target := r.URL.RequestURI()
		if len(target) > maxTargetBytes {
			plain(w, http.StatusRequestURITooLong, sentenceTargetTooLong)
			return
		}
		if r.Header.Get("Upgrade") != "" {
			if allow != nil {
				plain(w, http.StatusForbidden, sentenceBadAnswer)
				return
			}
			s.socket(w, r, rec, target)
			return
		}
		header := r.Header.Clone()
		removeHopHeaders(header)
		headers, ok := linkHeaders(header)
		if !ok {
			plain(w, http.StatusRequestHeaderFieldsTooLarge, sentenceHeadersTooMany)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				plain(w, http.StatusRequestEntityTooLarge, sentenceBodyTooLarge)
				return
			}
			plain(w, http.StatusBadRequest, sentenceBadAnswer)
			return
		}
		// The body always follows as bytes and an end, also when it is empty, so the machine knows
		// where the request ends.
		if body == nil {
			body = []byte{}
		}
		request := machinecalls.Request{
			Call: &linkv1.MachineCall{Kind: &linkv1.MachineCall_HttpExchange{HttpExchange: &linkv1.HttpExchange{
				PreviewId: id, Method: r.Method, Target: target, Headers: headers,
			}}},
			Upload:   body,
			Download: maxResponseBody,
		}
		started := false
		if display.Relayed(r) {
			request.Stream = func(reply *linkv1.CallReply) io.Writer {
				started = true
				if !writeHead(w, reply.GetHttpExchange(), -1) {
					return io.Discard
				}
				w.(http.Flusher).Flush()
				return flushedBody{w}
			}
		}
		result, err := s.machines.Call(r.Context(), rec.machineID, request)
		if started {
			if err != nil || result.EndError != nil {
				// A partial answer must not look like a successful end of stream.
				panic(http.ErrAbortHandler)
			}
			return
		}
		if err != nil {
			status, sentence := http.StatusBadGateway, sentenceUnreachable
			var ce *connect.Error
			if errors.As(err, &ce) {
				sentence = ce.Message()
				if ce.Code() == connect.CodeDeadlineExceeded {
					status = http.StatusGatewayTimeout
				}
			}
			plain(w, status, sentence)
			return
		}
		if failure := result.Reply.GetError(); failure != nil {
			sentence := failure.GetDetail()
			if failure.GetKind() == linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND || sentence == "" || len(sentence) > 256 {
				sentence = errNotRunning.Error()
			}
			plain(w, http.StatusBadGateway, sentence)
			return
		}
		if result.EndError != nil {
			plain(w, http.StatusBadGateway, sentenceBadAnswer)
			return
		}
		if writeHead(w, result.Reply.GetHttpExchange(), len(result.Data)) {
			_, _ = w.Write(result.Data)
		}
	})
}

type flushedBody struct{ http.ResponseWriter }

func (w flushedBody) Write(data []byte) (int, error) {
	n, err := w.ResponseWriter.Write(data)
	w.ResponseWriter.(http.Flusher).Flush()
	return n, err
}

// writeHead checks a product's headers before committing either a buffered or a streamed reply.
func writeHead(w http.ResponseWriter, head *linkv1.HttpResponseHead, length int) bool {
	if head == nil || head.GetStatus() < 200 || head.GetStatus() > 999 ||
		len(head.GetHeaders()) > maxHeaders {
		plain(w, http.StatusBadGateway, sentenceBadAnswer)
		return false
	}
	out := make(http.Header, len(head.GetHeaders()))
	for _, h := range head.GetHeaders() {
		name := h.GetName()
		if name == "" || len(name)+len(h.GetValue()) > maxHeaderBytes || !validHeader(name, h.GetValue()) {
			plain(w, http.StatusBadGateway, sentenceBadAnswer)
			return false
		}
		out.Add(name, h.GetValue())
	}
	removeHopHeaders(out)
	out.Del("Content-Length")
	if display.ForbiddenSetCookie(out) {
		// The display listener refuses the same answer. The check here keeps its body unread.
		plain(w, http.StatusBadGateway, "The page set a cookie of the website.")
		return false
	}
	for name, values := range out {
		w.Header()[name] = values
	}
	if length >= 0 {
		w.Header().Set("Content-Length", strconv.Itoa(length))
	}
	w.WriteHeader(int(head.GetStatus()))
	return true
}

// linkHeaders turns a request's headers into the link's headers, at most 100 of at most 8 KiB.
func linkHeaders(header http.Header) ([]*linkv1.HttpHeader, bool) {
	var out []*linkv1.HttpHeader
	for name, values := range header {
		for _, value := range values {
			if len(out) == maxHeaders || len(name)+len(value) > maxHeaderBytes {
				return nil, false
			}
			out = append(out, &linkv1.HttpHeader{Name: name, Value: value})
		}
	}
	return out, true
}

// validHeader accepts a header name of token characters and a value without a line break or a
// zero byte.
func validHeader(name, value string) bool {
	if textproto.CanonicalMIMEHeaderKey(name) == "" || strings.ContainsAny(value, "\r\n\x00") {
		return false
	}
	for _, c := range name {
		if c <= ' ' || c >= 0x7f || strings.ContainsRune("\"(),/:;<=>?@[\\]{}", c) {
			return false
		}
	}
	return true
}

// ImportPage binds every resource fetch to the same launch and assignment.
// The caller cannot supply a host, port, checkout or request credentials.
func (s *Service) ImportPage(id, launch, agent, assignment string) http.Handler {
	return s.boundProxy(id, func(ctx context.Context, tx *store.ReadTx) bool {
		current, err := ImportLaunch(ctx, tx, id, agent)
		return err == nil && current.ID == launch && current.Assignment == assignment
	})
}

type Launch struct {
	ID, Assignment string
	// SourceCommit is the commit that the checkout contained when the application started.
	SourceCommit string
}

// ErrImportStarting is returned only after checking the caller's assignment.
var ErrImportStarting = store.NewDomainError("The managed preview is still starting. Ask the launching lead to check its status with the same start_import_preview arguments. No shared tab is needed.")

// WaitImportLaunch runs after the tool transaction has committed. Never hold
// the machine lock while waiting for the runner to publish its ready event.
func WaitImportLaunch(ctx context.Context, db *store.Store, id, agent string, expected Launch) error {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	limit := time.NewTimer(8 * time.Second)
	defer limit.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-limit.C:
			return ErrImportStarting
		case <-ticker.C:
		}
		err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			current, err := ImportLaunch(ctx, tx, id, agent)
			if (err == nil || errors.Is(err, ErrImportStarting)) && current != expected {
				return pgx.ErrNoRows
			}
			return err
		})
		if !errors.Is(err, ErrImportStarting) {
			return err
		}
	}
}

// A failed launch and a live page have the same access boundary. Only
// the latter can grant a browser session or authorize a resource request.
const importLaunchAccess = ` FROM import_preview_launches b
    JOIN previews v ON v.id=b.preview_id
    JOIN projects p ON p.id=v.project_id
    JOIN import_options o ON o.project_id=p.id
    JOIN project_stages ps ON ps.project_id=p.id
    JOIN agents owner ON owner.id=b.agent_id AND owner.project_id=p.id
    JOIN agents a ON a.project_id=p.id
    LEFT JOIN teams t ON t.id=owner.id AND t.project_id=p.id AND NOT t.deleted
    LEFT JOIN sprints sp ON sp.project_id=p.id AND sp.id=ANY(t.sprint_ids) AND sp.phase_id <> 'done'
    LEFT JOIN tasks task ON task.holder_agent_id=a.id AND task.sprint_id=sp.id AND task.state='claimed'
    LEFT JOIN import_review_workers rw ON rw.worker_id=a.id AND rw.project_id=p.id
      AND rw.answer IS NULL AND rw.area IN ('interface','integration')
    LEFT JOIN import_candidate_reviews rc ON rc.project_id=rw.project_id AND rc.manifest=rw.manifest
      AND rc.problem='' AND rc.verdict=''
    WHERE v.id=$1 AND b.builder_assignment IS NULL AND NOT b.superseded AND NOT b.owner_started AND a.id=$2
    AND owner.worktree_path=b.checkout AND owner.machine_id=v.machine_id
    AND (owner.id=p.lead_agent_id OR (owner.role='team_lead' AND owner.started_by_agent_id=p.lead_agent_id AND sp.id IS NOT NULL))
    AND owner.state NOT IN ('failed','stopped')
    AND p.import_request_id IS NOT NULL AND NOT p.archived AND NOT p.deleted
    AND o.setup_policy IN ('prepare','manual') AND ps.phase_id IN ('define','import')
    AND (a.id=owner.id OR a.id=p.lead_agent_id
      OR (a.started_by_agent_id=owner.id AND task.id IS NOT NULL AND a.role IN ('builder','test_writer','reviewer'))
      OR (a.started_by_agent_id=owner.id AND a.role='team_lead' AND EXISTS (
          SELECT 1 FROM teams child WHERE child.id=a.id AND NOT child.deleted AND child.project_id=p.id AND cardinality(child.sprint_ids)>0))
      OR (a.role='reviewer' AND a.started_by_agent_id=p.lead_agent_id AND rc.project_id IS NOT NULL))`
const importAssignment = `b.launch_id,b.source_commit,a.start_id || '/' || coalesce(task.id,'') || '/' || coalesce(task.last_event_number,0)::text
    || coalesce('/' || rc.manifest || '/' || rw.assignment_id,'')`

// FailedImportLaunch returns no details when the caller lost access or
// the launch changed while the browser was waiting for startup.
func FailedImportLaunch(ctx context.Context, q querier, id, agent string, expected *Launch) (*web.ImportPreviewFailure, error) {
	var current Launch
	r := record{id: id}
	err := q.QueryRow(ctx, `SELECT v.port,b.failure_reason,coalesce(b.sprint_id,''),`+importAssignment+importLaunchAccess+` AND a.state='working' AND v.state IN ('failed','stopped')`, id, agent).Scan(&r.port, &r.reason, &r.sprint, &current.ID, &current.SourceCommit, &current.Assignment)
	if errors.Is(err, pgx.ErrNoRows) {
		r, current, err = builderLaunch(ctx, q, id, agent)
		if err == nil && r.state != stateFailed && r.state != stateStopped {
			return nil, nil
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if expected != nil && current != *expected {
		return nil, nil
	}
	return r.importFailure(), nil
}

// ImportLaunch limits access to the lead, its assigned workers, and the
// independent reviewer of the very same deliverable.
func ImportLaunch(ctx context.Context, q querier, id, agent string) (Launch, error) {
	return importLaunch(ctx, q, id, agent, false)
}

// DrawingLaunch also admits a submitted job between the caller's turns.
// New calls still require a working agent before reaching the drawing tools.
func DrawingLaunch(ctx context.Context, q querier, id, agent string) (Launch, error) {
	return importLaunch(ctx, q, id, agent, true)
}

// StoppedDrawingLaunch names the stop of a preview that DrawingLaunch would admit while it runs. A team can
// draw from the preview of the Import lead, which is no failure of the team's own launch.
func StoppedDrawingLaunch(ctx context.Context, q querier, id, agent string) (*web.ImportPreviewFailure, error) {
	r := record{id: id}
	err := q.QueryRow(ctx, `SELECT v.port,b.failure_reason,coalesce(b.sprint_id,'')`+importLaunchAccess+` AND a.state IN ('working','idle') AND v.state='stopped'`, id, agent).Scan(&r.port, &r.reason, &r.sprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r.importFailure(), nil
}

func importLaunch(ctx context.Context, q querier, id, agent string, queued bool) (Launch, error) {
	var info Launch
	var state string
	err := q.QueryRow(ctx, `SELECT v.state,`+importAssignment+importLaunchAccess+` AND (a.state='working' OR ($3 AND a.state='idle')) AND v.state IN ('running','starting')`, id, agent, queued).Scan(&state, &info.ID, &info.SourceCommit, &info.Assignment)
	if !queued && errors.Is(err, pgx.ErrNoRows) {
		var r record
		r, info, err = builderLaunch(ctx, q, id, agent)
		state = r.state
		if err == nil && !active(state) {
			return Launch{}, pgx.ErrNoRows
		}
	}
	if err == nil && state == stateStarting {
		return info, ErrImportStarting
	}
	return info, err
}
