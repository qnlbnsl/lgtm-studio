package board

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

// The posts of a project's Message board.
//
// A post belongs to one channel. It has an author, its addressees, a kind, a text, and whether it
// needs a reply. Only a post that needs a reply wakes its agent addressees, because every wake
// costs a full turn. A reply from an addressee answers the post that it replies to, and wakes the
// agent that asked. A post that needs no reply is stored, and its addressees read it with
// read_posts.

// The limits of posts, as the contract states them.
const (
	maxPostBytes      = 8192
	maxPostAddressees = 16
	maxOpenPosts      = 16
	maxReadPosts      = 32
	maxListedPosts    = 200
	maxWatchedPosts   = 500
)

// The states of a post, as the table stores them.
const (
	postNoReply = int32(webv1.PostStatus_POST_STATUS_NO_REPLY_NEEDED)
	postOpen    = int32(webv1.PostStatus_POST_STATUS_OPEN)
	postAnswer  = int32(webv1.PostStatus_POST_STATUS_ANSWERED)
	postClosed  = int32(webv1.PostStatus_POST_STATUS_CLOSED_BY_OWNER)
)

// ownerName is the name of the owner as an agent reads it on a post.
const ownerName = "Owner"

// WakeFunc delivers a post to an agent as a message, in the caller's write, which holds the lock of
// the agent's machine. A working agent receives it in its turn, and an idle agent begins a turn
// with it. authorAgentID is empty when the owner wrote the post. WakeAgent reports
// true only if it queued a prompt or steer command in this write. A deferred or
// refused wake leaves the post available through read_posts.
type WakeFunc func(ctx context.Context, tx *store.Tx, machineID, agentID, authorAgentID, postID, text string) (bool, error)

// wakes holds the wake function of each Board. It lives here and not in Board, because Board's
// file belongs to another work item.
var wakes sync.Map

// SetWake installs the function that delivers a post that needs a reply. Call it once, before the
// server serves. Without it, a post wakes no agent.
func (b *Board) SetWake(wake WakeFunc) { wakes.Store(b, wake) }

func (b *Board) wakeFunc() WakeFunc {
	if wake, ok := wakes.Load(b); ok {
		return wake.(WakeFunc)
	}
	return nil
}

// postRow is a post as the Message board's rules read it.
type postRow struct {
	ID         string
	ProjectID  string
	ChannelID  string
	Sequence   int64
	Author     *string
	Kind       int32
	Text       string
	Purged     bool
	ToAgents   []string
	ToOwner    bool
	NeedsReply bool
	Status     int32
	ReplyTo    *string
	TaskID     *string
	SentAt     time.Time
	AnsweredAt *time.Time
}

const postColumns = `
SELECT p.id, p.project_id, p.channel_id, p.sequence, p.author_agent_id, p.kind, p.text, p.to_agent_ids, p.to_owner,
    p.needs_reply, p.status, p.reply_to_post_id, p.task_id, p.sent_at, p.answered_at, p.purged`

const postSelect = postColumns + `
FROM posts p JOIN projects project ON project.id = p.project_id AND NOT project.deleted`

func scanPostRow(row pgx.Row, extra ...any) (postRow, error) {
	var p postRow
	err := row.Scan(append([]any{&p.ID, &p.ProjectID, &p.ChannelID, &p.Sequence, &p.Author, &p.Kind, &p.Text,
		&p.ToAgents, &p.ToOwner, &p.NeedsReply, &p.Status, &p.ReplyTo, &p.TaskID, &p.SentAt, &p.AnsweredAt, &p.Purged}, extra...)...)
	return p, err
}

// readPost reads a post of a project. It returns found false when the project has no such post.
func readPost(ctx context.Context, q querier, projectID, postID string) (postRow, bool, error) {
	if !validID(postID) {
		return postRow{}, false, nil
	}
	p, err := scanPostRow(q.QueryRow(ctx, postSelect+" WHERE p.id = $1 AND ($2 = '' OR p.project_id = $2)", postID, projectID))
	if errors.Is(err, pgx.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

// addressedTo reports whether a post is for an agent, or for the owner when agentID is empty.
func (p postRow) addressedTo(agentID string) bool {
	if agentID == ownerReader {
		return p.ToOwner
	}
	return slices.Contains(p.ToAgents, agentID)
}

// draft is a post whose channel and addressees are settled, before it is stored.
type draft struct {
	continuations []*webv1.ModelContinuationBinding
	authorBinding *webv1.ModelContinuationBinding
	project       project
	channel       channelRow
	author        *Agent // Absent for the owner.
	toAgents      []string
	toOwner       bool
	kind          int32
	text          string
	needsReply    bool
	replyTo       *postRow
	task          *taskRow
}

var (
	errPostKind      = invalid("The kind of the post is not known.")
	errPostText      = invalid("The text of a post must be nonblank and at most 8,192 bytes.")
	errPostAddressed = invalid("A post needs an addressee.")
	errPostTooMany   = invalid("A post has at most 16 addressees.")
	errPostReplyTo   = invalid("No post of your channels has that identifier.")
	errPostOpen      = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TOO_MANY_OPEN_POSTS,
		"You have 16 open posts that need a reply. Wait for an answer before you ask again.")
)

func unreachable(sentence string) error {
	return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_POST_UNREACHABLE, sentence)
}

// checkPostFields checks the fields that every post shares.
func checkPostFields(ctx context.Context, q querier, projectID string, kind int32, text string, toAgents []string, taskID *string) (*taskRow, error) {
	if kind < int32(linkv1.PostKind_POST_KIND_NOTE) || kind > int32(linkv1.PostKind_POST_KIND_ANSWER) {
		return nil, errPostKind
	}
	if strings.TrimSpace(text) == "" || !validText(text, maxPostBytes) {
		return nil, errPostText
	}
	if len(toAgents) > maxPostAddressees {
		return nil, errPostTooMany
	}
	if taskID == nil {
		return nil, nil
	}
	task, found, err := readTask(ctx, q, projectID, *taskID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errTaskUnknown
	}
	return &task, nil
}

// addAgent adds an agent to a list of addressees once.
func addAgent(list []string, id string) []string {
	if slices.Contains(list, id) {
		return list
	}
	return append(list, id)
}

// Post is the tool post of every agent with tools. A worker posts to its lead, to its team, to
// another worker of its team, and to the owner. A lead posts to its team, to any of its workers,
// and to the owner. The caller's write holds the lock of its machine.
//
// The channel of a post is the channel of the post that it answers; otherwise the team's channel
// for a post to the team or to several addressees; otherwise the direct channel of the caller and
// its one addressee. A reply that names no addressee is for the author of the post that it answers.
func (b *Board) Post(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.PostRequest) (*linkv1.PostResult, error) {
	if b.modelPolicy != nil {
		if err := modelpolicy.Lock(ctx, tx); err != nil {
			return nil, err
		}
	}
	caller, err := ReadAgent(ctx, tx, callerID)
	if err != nil {
		return nil, err
	}
	p, found, err := b.lockProject(ctx, tx, caller.ProjectID, true)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, "The agent's project was not found.")
	}
	task, err := checkPostFields(ctx, tx, p.ID, int32(req.GetKind()), req.GetText(), req.GetToAgentIds(), req.TaskId)
	if err != nil {
		return nil, err
	}
	team := teamOf(caller)
	d := draft{project: p, author: &caller, toOwner: req.GetToOwner(), kind: int32(req.GetKind()), text: req.GetText(),
		needsReply: req.GetNeedsReply(), task: task, continuations: req.Continuations, authorBinding: req.AuthorContinuation}

	// The named addressees must belong to the caller's team.
	named := slices.Clone(req.GetToAgentIds())
	if req.GetToLead() {
		lead := leadOf(caller)
		if lead == "" {
			return nil, unreachable("A project lead has no lead to post to.")
		}
		named = append(named, lead)
	}
	for _, id := range named {
		if id == caller.ID {
			return nil, invalid("A post cannot be addressed to its author.")
		}
		if !validID(id) {
			return nil, unreachable("No agent of your team has that identifier.")
		}
		agent, err := ReadAgent(ctx, tx, id)
		var refusal *Refusal
		if errors.As(err, &refusal) || err == nil && !reaches(caller, agent) {
			return nil, unreachable("Agent " + id + " is not in your team.")
		}
		if err != nil {
			return nil, err
		}
		d.toAgents = addAgent(d.toAgents, id)
	}

	// A worker of a need-to-know team posts only to its lead, its paired worker or the owner, in a
	// direct channel. Stage 2, part 9.
	private, err := b.checkNeedToKnow(ctx, tx, caller, req.GetToTeam(), d.toAgents)
	if err != nil {
		return nil, err
	}
	// A lead's post to other leads belongs in the project's Leads channel.
	toLeads, err := toOtherLeads(ctx, tx, caller, d.toAgents)
	if err != nil {
		return nil, err
	}
	// A channel that does not exist yet is made only after every check below, because a refused
	// post writes nothing but the call's receipt.
	saved := true
	switch {
	case req.ReplyToPostId != nil:
		reply, found, err := readPost(ctx, tx, p.ID, req.GetReplyToPostId())
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, errPostReplyTo
		}
		c, found, err := readChannel(ctx, tx, p.ID, reply.ChannelID)
		if err != nil {
			return nil, err
		}
		if !found || !canRead(c, caller) {
			return nil, errPostReplyTo
		}
		d.channel, d.replyTo = c, &reply
	case toLeads && !req.GetToTeam():
		if d.channel, saved, err = findLeadsChannel(ctx, tx, p.ID); err != nil {
			return nil, err
		}
	case req.GetToTeam() || len(d.toAgents) > 1 || len(d.toAgents) == 1 && d.toOwner && !private:
		if d.channel, saved, err = findTeamChannel(ctx, tx, p.ID, team); err != nil {
			return nil, err
		}
	case len(d.toAgents) == 1:
		other, err := ReadAgent(ctx, tx, d.toAgents[0])
		if err != nil {
			return nil, err
		}
		if d.channel, saved, err = findDirectChannel(ctx, tx, p.ID, caller, &other); err != nil {
			return nil, err
		}
	case d.toOwner:
		if d.channel, saved, err = findDirectChannel(ctx, tx, p.ID, caller, nil); err != nil {
			return nil, err
		}
	default:
		return nil, errPostAddressed
	}

	members, err := agentMembers(ctx, tx, d.channel)
	if err != nil {
		return nil, err
	}
	if req.GetToTeam() {
		// A post to the team is for every living agent of the channel but its author.
		rows, err := tx.Query(ctx, "SELECT id FROM agents WHERE id = ANY($1) AND state NOT IN ('stopped', 'failed') ORDER BY id",
			members)
		if err != nil {
			return nil, err
		}
		living, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		for _, id := range living {
			if id != caller.ID {
				d.toAgents = addAgent(d.toAgents, id)
			}
		}
	}
	for _, id := range d.toAgents {
		if !slices.Contains(members, id) {
			return nil, unreachable("Agent " + id + " is not a member of the channel of the post that you answer.")
		}
	}
	if d.replyTo != nil && len(d.toAgents) == 0 && !d.toOwner {
		switch author := d.replyTo.Author; {
		case author == nil:
			d.toOwner = true
		case *author != caller.ID:
			d.toAgents = []string{*author}
		}
	}
	if private {
		// A reply that names no addressee is for the author of the post that it answers, who must
		// be the worker's lead or its paired worker as well.
		if _, err := b.checkNeedToKnow(ctx, tx, caller, false, d.toAgents); err != nil {
			return nil, err
		}
	}
	if len(d.toAgents) == 0 && !d.toOwner {
		return nil, errPostAddressed
	}
	if p.Import && caller.ID != p.LeadID && d.toOwner && (d.needsReply || req.GetKind() == linkv1.PostKind_POST_KIND_QUESTION) {
		return nil, invalid("Only the import lead asks the owner. Send the question to your lead with to_lead and needs_reply.")
	}
	if d.needsReply {
		var open int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM posts WHERE author_agent_id = $1 AND status = 2", caller.ID).
			Scan(&open); err != nil {
			return nil, err
		}
		if open >= maxOpenPosts {
			return nil, errPostOpen
		}
	}
	if !saved {
		if err := saveChannel(ctx, tx, d.channel); err != nil {
			return nil, err
		}
	}
	id, woken, err := b.writePost(ctx, tx, d)
	if err != nil {
		return nil, err
	}
	result := &linkv1.PostResult{PostId: id, WokenAgentIds: woken}
	if b.modelPolicy != nil {
		result.WakeOutcomes, err = b.modelPolicy.WakeOutcomes(ctx, tx, id)
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

// writePost stores a post whose channel and addressees are settled, answers the post that it
// replies to when its author is an addressee of that post, and wakes the agents that the post
// wakes. It returns the post's identifier and the agents that it woke.
func (b *Board) writePost(ctx context.Context, tx *store.Tx, d draft) (string, []string, error) {
	authorID := ownerReader
	if d.author != nil {
		authorID = d.author.ID
	}
	if d.channel.Archived {
		return "", nil, invalid("The channel is archived.")
	}
	var sequence int64
	if err := tx.QueryRow(ctx, `
UPDATE channels SET last_sequence = last_sequence + 1, last_post_at = transaction_timestamp()
WHERE id = $1 RETURNING last_sequence`, d.channel.ID).Scan(&sequence); err != nil {
		return "", nil, err
	}
	id, err := store.NewID()
	if err != nil {
		return "", nil, err
	}
	status := postNoReply
	if d.needsReply {
		status = postOpen
	}
	var author, replyTo, taskID *string
	if d.author != nil {
		author = &authorID
	}
	if d.replyTo != nil {
		replyTo = &d.replyTo.ID
	}
	if d.task != nil {
		taskID = &d.task.ID
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO posts (id, project_id, channel_id, sequence, author_agent_id, kind, text, to_agent_ids, to_owner,
    needs_reply, status, reply_to_post_id, task_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		id, d.project.ID, d.channel.ID, sequence, author, d.kind, d.text, nonNil(d.toAgents), d.toOwner,
		d.needsReply, status, replyTo, taskID); err != nil {
		return "", nil, err
	}

	if b.modelPolicy != nil && d.author != nil {
		if err := b.modelPolicy.SavePostAuthor(ctx, tx, id, authorID, d.authorBinding); err != nil {
			return "", nil, err
		}
	}
	// A reply from an addressee answers an open post, and wakes the agent that asked.
	wake := []string{}
	if d.needsReply {
		wake = append(wake, d.toAgents...)
	}
	answered := d.replyTo != nil && d.replyTo.Status == postOpen && d.replyTo.addressedTo(authorID)
	if answered {
		if _, err := tx.Exec(ctx, "UPDATE posts SET status = 3, answered_at = transaction_timestamp() WHERE id = $1",
			d.replyTo.ID); err != nil {
			return "", nil, err
		}
		if err := recordPost(tx, d.project.ID, d.replyTo.ID); err != nil {
			return "", nil, err
		}
		if asker := d.replyTo.Author; asker != nil && *asker != authorID {
			wake = addAgent(wake, *asker)
		}
	}
	if b.modelPolicy != nil && d.replyTo != nil && d.replyTo.addressedTo(authorID) && d.replyTo.Author != nil && *d.replyTo.Author != authorID {
		wake = addAgent(wake, *d.replyTo.Author)
	}
	if err := recordPost(tx, d.project.ID, id); err != nil {
		return "", nil, err
	}
	if err := recordChannel(tx, d.project.ID, d.channel.ID); err != nil {
		return "", nil, err
	}

	woken := []string{}
	deliver := b.wakeFunc()
	if len(wake) == 0 {
		return id, woken, nil
	}
	authorName := ownerName
	if d.author != nil {
		authorName = d.author.Name
	}
	for _, agentID := range wake {
		if agentID == authorID {
			continue
		}
		if b.modelPolicy != nil {
			binding, err := d.wakeBinding(ctx, tx, b.modelPolicy, agentID)
			if err != nil {
				return "", nil, err
			}
			outcome, err := b.modelPolicy.SaveWake(ctx, tx, id, agentID, binding)
			if err != nil {
				return "", nil, err
			}
			if outcome.Refusal != 0 {
				continue
			}
		}
		if deliver == nil {
			continue
		}
		text := wakeText(id, authorName, d, answered && d.replyTo.Author != nil && *d.replyTo.Author == agentID)
		ok, err := deliver(ctx, tx, d.project.MachineID, agentID, authorID, id, text)
		if err != nil {
			return "", nil, err
		}
		if ok {
			woken = append(woken, agentID)
		}
	}
	return id, woken, nil
}

// A reply always uses the original author's saved binding, even when absent.
// When an agent omits all recipient bindings, Post resolves each addressee
// once under the policy lock. Delivery retries use the stored decision.
func (d draft) wakeBinding(ctx context.Context, tx *store.Tx, policy *modelpolicy.Service, agentID string) (*webv1.ModelContinuationBinding, error) {
	if d.replyTo != nil && d.replyTo.Author != nil && *d.replyTo.Author == agentID {
		return policy.PostAuthor(ctx, tx, d.replyTo.ID)
	}
	if d.author != nil && len(d.continuations) == 0 {
		binding, err := policy.Binding(ctx, tx, agentID)
		if errors.Is(err, modelpolicy.ErrAssignment) {
			return nil, nil // SaveWake records the refusal and preserves the post.
		}
		return binding, err
	}
	var binding *webv1.ModelContinuationBinding
	for _, candidate := range d.continuations {
		if candidate.GetRecipientAgentId() == agentID {
			if binding != nil {
				return nil, nil // Duplicate bindings are ambiguous.
			}
			binding = candidate
		}
	}
	return binding, nil
}

// kindWords names the kinds of a post in the message that wakes an agent.
var kindWords = map[int32]string{
	int32(linkv1.PostKind_POST_KIND_NOTE):     "a note",
	int32(linkv1.PostKind_POST_KIND_QUESTION): "a question",
	int32(linkv1.PostKind_POST_KIND_REQUEST):  "a request",
	int32(linkv1.PostKind_POST_KIND_HANDOFF):  "a handoff",
	int32(linkv1.PostKind_POST_KIND_BLOCKED):  "a report that the author is blocked",
	int32(linkv1.PostKind_POST_KIND_DONE):     "a report that the author is done",
	int32(linkv1.PostKind_POST_KIND_DECISION): "a decision",
	int32(linkv1.PostKind_POST_KIND_ANSWER):   "an answer",
}

// wakeText composes the message that delivers a post to an agent. It stays within the 32
// kibibytes of a message, because the text of a post is at most 8 kibibytes.
func wakeText(postID, authorName string, d draft, answersYours bool) string {
	prefix, body, reply := PostWakeTextParts(postID, d.text)
	var text strings.Builder
	text.WriteString(prefix + authorName + " in " + d.channel.Name + ", " + kindWords[d.kind])
	if d.task != nil {
		text.WriteString(" about task " + d.task.label() + ", " + d.task.Title)
	}
	if answersYours {
		text.WriteString(", answers your post " + d.replyTo.ID)
	}
	text.WriteString(body)
	if d.needsReply {
		text.WriteString(reply)
	}
	return text.String()
}

// PostWakeTextParts returns the fixed prefix, body and optional reply line of the wake.
// The Agents part uses them to identify a wake carried by an automatic restart.
func PostWakeTextParts(postID, text string) (prefix, body, reply string) {
	return "Post " + postID + " from ", ":\n\n" + text,
		"\n\nThe post needs your reply: use the tool post with reply_to_post_id " + postID + "."
}

// recordPost records a change of a post for WatchPosts.
func recordPost(tx *store.Tx, projectID, postID string) error {
	return tx.RecordOnce(store.ChangeRef{Topic: topicPosts, Scope: projectID, Key: postID, Change: store.Saved})
}

// ReadPosts is the tool read_posts: the posts of the caller's channels that others wrote, oldest
// first, until the next would pass 60 kibibytes, and whether more exist. Without include_read it
// returns the posts that the caller has not read. With include_read it returns the newest posts,
// read or not. It marks the returned posts read: the caller's read mark of a channel moves to the
// newest returned post of the channel, when no older unread post of the channel was left out.
func (b *Board) ReadPosts(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.ReadPostsRequest) (*linkv1.ReadPostsResult, error) {
	caller, err := ReadAgent(ctx, tx, callerID)
	if err != nil {
		return nil, err
	}
	limit := int(req.GetLimit())
	switch {
	case limit == 0:
		limit = maxReadPosts
	case limit > maxReadPosts:
		return nil, invalid("The limit of read_posts is from 1 to 32.")
	}
	order := "p.ord"
	if req.GetIncludeRead() {
		order = "p.ord DESC"
	}
	rows, err := tx.Query(ctx, postColumns+`, c.name, coalesce(a.name, '')
FROM posts p
JOIN channels c ON c.id = p.channel_id
LEFT JOIN channel_reads r ON r.channel_id = p.channel_id AND r.reader = $2
LEFT JOIN agents a ON a.id = p.author_agent_id
WHERE c.project_id = $1 AND `+readableChannels+` AND p.author_agent_id IS DISTINCT FROM $2
    AND ($4 OR p.sequence > coalesce(r.sequence, 0))
ORDER BY `+order+` LIMIT $5`, caller.ProjectID, caller.ID, teamOf(caller), req.GetIncludeRead(), limit+1)
	if err != nil {
		return nil, err
	}
	type readRow struct {
		post    postRow
		channel string
		author  string
	}
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (readRow, error) {
		var r readRow
		var err error
		r.post, err = scanPostRow(row, &r.channel, &r.author)
		return r, err
	})
	if err != nil {
		return nil, err
	}
	result := &linkv1.ReadPostsResult{}
	marks := map[string][2]int64{} // The lowest and highest returned sequence of each channel.
	size := 0
	for i, r := range found {
		view := &linkv1.PostView{
			PostId: r.post.ID, ChannelName: r.channel, AuthorAgentId: r.post.Author, AuthorName: r.author,
			FromOwner: r.post.Author == nil, Kind: linkv1.PostKind(r.post.Kind), Text: r.post.Text,
			NeedsReply: r.post.NeedsReply, ReplyToPostId: r.post.ReplyTo, TaskId: r.post.TaskID,
			SentAt: timestamppb.New(r.post.SentAt),
		}
		if view.FromOwner {
			view.AuthorName = ownerName
		}
		// Chat reads do not grant authority to resume another agent's work.
		if b.modelPolicy != nil && !caller.isChat() {
			view.AuthorContinuation, err = b.modelPolicy.PostAuthor(ctx, tx, r.post.ID)
			if err != nil {
				return nil, err
			}
			view.WakeOutcomes, err = b.modelPolicy.WakeOutcomes(ctx, tx, r.post.ID)
			if err != nil {
				return nil, err
			}
		}
		size += proto.Size(view) + 4
		if i == limit || size > maxListBytes {
			result.More = true
			break
		}
		result.Posts = append(result.Posts, view)
		span, seen := marks[r.post.ChannelID]
		if !seen {
			span = [2]int64{r.post.Sequence, r.post.Sequence}
		}
		span[0], span[1] = min(span[0], r.post.Sequence), max(span[1], r.post.Sequence)
		marks[r.post.ChannelID] = span
	}
	if req.GetIncludeRead() {
		slices.Reverse(result.Posts)
	}
	if len(marks) == 0 {
		return result, nil
	}
	channels := make([]string, 0, len(marks))
	lows := make([]int64, 0, len(marks))
	highs := make([]int64, 0, len(marks))
	for channel, span := range marks {
		channels, lows, highs = append(channels, channel), append(lows, span[0]), append(highs, span[1])
	}
	_, err = tx.Exec(ctx, `
INSERT INTO channel_reads (channel_id, reader, sequence)
SELECT m.channel_id, $1, m.high FROM unnest($2::text[], $3::bigint[], $4::bigint[]) AS m(channel_id, low, high)
WHERE NOT EXISTS (
    SELECT FROM posts p LEFT JOIN channel_reads r ON r.channel_id = p.channel_id AND r.reader = $1
    WHERE p.channel_id = m.channel_id AND p.sequence < m.low AND p.sequence > coalesce(r.sequence, 0)
        AND p.author_agent_id IS DISTINCT FROM $1)
ON CONFLICT (channel_id, reader) DO UPDATE SET sequence = GREATEST(channel_reads.sequence, EXCLUDED.sequence)`,
		caller.ID, channels, lows, highs)
	return result, err
}

// The owner's actions on posts, which WorkService calls in its keyed write.

// ownerRefusal turns a rule that the owner's post broke into the refusal of the owner's call.
func ownerRefusal(err error) error {
	var refusal *Refusal
	if !errors.As(err, &refusal) {
		return err
	}
	switch refusal.Kind {
	case linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_UNKNOWN:
		return ownerError{codeNotFound, refusal.Sentence}
	default:
		return ownerError{codeInvalidArgument, refusal.Sentence}
	}
}

// ownerCreatePost writes a post of the owner. The post goes to the named channel, or to the
// direct channel of the owner and one named agent, or to the team channel of several named agents
// of one team, or to the channel of the post that it answers. A post to a channel that names no
// agent is for every agent of the channel.
func (b *Board) ownerCreatePost(ctx context.Context, tx *store.Tx, req *webv1.CreatePostRequest) (string, error) {
	p, found, err := b.lockProject(ctx, tx, req.GetProjectId(), false)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ownerError{codeNotFound, "The project was not found."}
	}
	task, err := checkPostFields(ctx, tx, p.ID, int32(req.GetKind()), req.GetText(), req.GetToAgentIds(), req.TaskId)
	if err != nil {
		return "", ownerRefusal(err)
	}
	d := draft{project: p, kind: int32(req.GetKind()), text: req.GetText(), needsReply: req.GetNeedsReply(), task: task, continuations: req.Continuations}
	var named []Agent
	for _, id := range req.GetToAgentIds() {
		agent, err := ReadAgent(ctx, tx, id)
		var refusal *Refusal
		if errors.As(err, &refusal) || err == nil && (agent.ProjectID != p.ID || agent.isChat()) {
			return "", ownerError{codeInvalidArgument, "An addressee is not an agent of the project."}
		}
		if err != nil {
			return "", err
		}
		if !slices.Contains(d.toAgents, id) {
			named, d.toAgents = append(named, agent), append(d.toAgents, id)
		}
	}
	if req.ReplyToPostId != nil {
		reply, found, err := readPost(ctx, tx, p.ID, req.GetReplyToPostId())
		if err != nil {
			return "", err
		}
		if !found {
			return "", ownerError{codeNotFound, "The post that the reply answers was not found."}
		}
		if req.ChannelId != nil && req.GetChannelId() != reply.ChannelID {
			return "", ownerError{codeInvalidArgument, "A reply belongs to the channel of the post that it answers."}
		}
		d.replyTo = &reply
	}

	newChannel := false
	switch {
	case d.replyTo != nil || req.ChannelId != nil:
		channelID := req.GetChannelId()
		if d.replyTo != nil {
			channelID = d.replyTo.ChannelID
		}
		c, found, err := readChannel(ctx, tx, p.ID, channelID)
		if err != nil {
			return "", err
		}
		if !found && d.replyTo == nil && channelID == defaultLeadsChannel(p.ID).ID {
			c, found, err = findLeadsChannel(ctx, tx, p.ID)
			if err != nil {
				return "", err
			}
			newChannel = !found
			found = c.ID == channelID
		}
		if !found {
			return "", ownerError{codeNotFound, "The channel was not found."}
		}
		d.channel = c
	case len(named) == 1:
		if d.channel, err = directChannel(ctx, tx, p.ID, named[0], nil); err != nil {
			return "", err
		}
	case len(named) > 1:
		team := teamOf(named[0])
		for _, agent := range named[1:] {
			if teamOf(agent) != team {
				return "", ownerError{codeInvalidArgument, "Name a channel for a post to agents of several teams."}
			}
		}
		if d.channel, err = teamChannel(ctx, tx, p.ID, team); err != nil {
			return "", err
		}
	default:
		return "", ownerError{codeInvalidArgument, "A post needs a channel or an addressee."}
	}

	members, err := agentMembers(ctx, tx, d.channel)
	if err != nil {
		return "", err
	}
	for _, id := range d.toAgents {
		if !slices.Contains(members, id) {
			return "", ownerError{codeInvalidArgument, "An addressee is not a member of the channel."}
		}
	}
	if len(d.toAgents) == 0 {
		if d.replyTo != nil && d.replyTo.Author != nil {
			d.toAgents = []string{*d.replyTo.Author}
		} else {
			d.toAgents = members
		}
	}
	if len(d.toAgents) == 0 {
		return "", ownerError{codeInvalidArgument, "A post needs an addressee."}
	}
	if newChannel {
		if err := saveChannel(ctx, tx, d.channel); err != nil {
			return "", err
		}
	}
	id, _, err := b.writePost(ctx, tx, d)
	return id, ownerRefusal(err)
}

// ownerSetPostAnswered marks an open post answered by the owner, or reopens a post that the owner
// closed. A post that is already in the asked state does not change.
func (b *Board) ownerSetPostAnswered(ctx context.Context, tx *store.Tx, postID string, answered bool) (string, error) {
	post, found, err := readPost(ctx, tx, "", postID)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ownerError{codeNotFound, "The post was not found."}
	}
	if _, found, err := b.lockProject(ctx, tx, post.ProjectID, false); err != nil {
		return "", err
	} else if !found {
		return "", ownerError{codeNotFound, "The project was not found."}
	}
	var status int32
	if err := tx.QueryRow(ctx, "SELECT status FROM posts WHERE id = $1", post.ID).Scan(&status); err != nil {
		return "", err
	}
	var set string
	switch {
	case status == postNoReply:
		return "", ownerError{codeFailedPrecondition, "The post needs no reply."}
	case answered && status == postOpen:
		set = "status = 4, answered_at = transaction_timestamp()"
	case !answered && status == postClosed:
		set = "status = 2, answered_at = NULL"
	case !answered && status == postAnswer:
		return "", ownerError{codeFailedPrecondition, "Only a post that the owner closed can be reopened."}
	default:
		return post.ID, nil
	}
	if _, err := tx.Exec(ctx, "UPDATE posts SET "+set+" WHERE id = $1", post.ID); err != nil {
		return "", err
	}
	if err := recordPost(tx, post.ProjectID, post.ID); err != nil {
		return "", err
	}
	return post.ID, recordChannel(tx, post.ProjectID, post.ChannelID)
}

// The records of WorkService.

func (p postRow) record() *webv1.Post {
	post := &webv1.Post{
		Id: p.ID, ProjectId: p.ProjectID, ChannelId: p.ChannelID, Sequence: uint64(p.Sequence),
		AuthorAgentId: p.Author, FromOwner: p.Author == nil, Kind: webv1.PostKind(p.Kind), Text: p.Text, Purged: p.Purged,
		ToAgentIds: p.ToAgents, ToOwner: p.ToOwner, NeedsReply: p.NeedsReply, Status: webv1.PostStatus(p.Status),
		ReplyToPostId: p.ReplyTo, TaskId: p.TaskID, SentAt: timestamppb.New(p.SentAt),
	}
	if p.AnsweredAt != nil {
		post.AnsweredAt = timestamppb.New(*p.AnsweredAt)
	}
	return post
}

func collectPosts(rows pgx.Rows, err error) ([]*webv1.Post, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*webv1.Post, error) {
		p, err := scanPostRow(row)
		return p.record(), err
	})
}

// watchedPosts reads every open post of a project and its newest 500 posts, oldest first.
func watchedPosts(ctx context.Context, q querier, projectID string) ([]*webv1.Post, error) {
	return collectPosts(q.Query(ctx, postSelect+`
WHERE p.project_id = $1 AND (p.status = 2 OR p.id IN (
    SELECT id FROM posts WHERE project_id = $1 ORDER BY ord DESC LIMIT $2))
ORDER BY p.ord`, projectID, maxWatchedPosts))
}

func loadPost(ctx context.Context, q querier, id string) (*webv1.Post, bool, error) {
	p, found, err := readPost(ctx, q, "", id)
	if err != nil || !found {
		return nil, false, err
	}
	return p.record(), true, nil
}

// olderPosts reads the posts of a channel before a sequence, at most limit of them, in ascending
// sequence, and whether still older posts exist. A sequence of zero reads from the newest post.
func olderPosts(ctx context.Context, q querier, projectID, channelID string, before uint64, limit int) ([]*webv1.Post, bool, error) {
	if before == 0 || before > math.MaxInt64 {
		before = math.MaxInt64
	}
	posts, err := collectPosts(q.Query(ctx, postSelect+`
WHERE p.project_id = $1 AND p.channel_id = $2 AND p.sequence < $3 ORDER BY p.sequence DESC LIMIT $4`,
		projectID, channelID, int64(before), limit+1))
	if err != nil {
		return nil, false, err
	}
	older := len(posts) > limit
	if older {
		posts = posts[:limit]
	}
	slices.Reverse(posts)
	return posts, older, nil
}

// WatchPosts sends every open post that needs a reply and the newest 500 posts of a project, then
// each change.
func (s *Service) WatchPosts(ctx context.Context, req *connect.Request[webv1.WatchPostsRequest], stream *connect.ServerStream[webv1.WatchPostsResponse]) error {
	projectID := req.Msg.GetProjectId()
	if !validID(projectID) {
		return errInvalidID
	}
	source := watch.Source[*webv1.Post]{
		Topic: topicPosts, Scope: projectID,
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*webv1.Post, error) {
			posts, err := watchedPosts(ctx, tx, projectID)
			if err == nil {
				err = s.board.fillPostModels(ctx, tx, posts)
			}
			return posts, err
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*webv1.Post, bool, error) {
			post, found, err := loadPost(ctx, tx, id)
			if err == nil && found {
				err = s.board.fillPostModels(ctx, tx, []*webv1.Post{post})
			}
			return post, found, err
		},
	}
	return serveWatch(ctx, s, source, func(m watch.Message[*webv1.Post]) error {
		response := &webv1.WatchPostsResponse{Position: &webv1.FeedPosition{Value: uint64(m.Position)}}
		switch {
		case m.Snapshot != nil:
			response.Change = &webv1.WatchPostsResponse_All{All: &webv1.PostList{Posts: m.Snapshot.Records}}
		case m.Saved != nil:
			response.Change = &webv1.WatchPostsResponse_Saved{Saved: *m.Saved}
		default:
			response.Change = &webv1.WatchPostsResponse_RemovedId{RemovedId: m.RemovedKey}
		}
		return stream.Send(response)
	})
}

// ListPosts returns older posts of a channel, at most 200 at a time.
func (s *Service) ListPosts(ctx context.Context, req *connect.Request[webv1.ListPostsRequest]) (*connect.Response[webv1.ListPostsResponse], error) {
	if _, ok := api.SessionVerifier(ctx); !ok {
		return nil, errSignIn
	}
	if !validID(req.Msg.GetProjectId()) || !validID(req.Msg.GetChannelId()) {
		return nil, errInvalidID
	}
	limit := int(min(req.Msg.GetLimit(), maxListedPosts))
	if limit == 0 {
		limit = maxListedPosts
	}
	response := &webv1.ListPostsResponse{}
	found := false
	err := s.board.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		_, ok, err := readChannel(ctx, tx, req.Msg.GetProjectId(), req.Msg.GetChannelId())
		if err != nil || !ok {
			return err
		}
		found = true
		response.Posts, response.HasOlderPosts, err = olderPosts(ctx, tx, req.Msg.GetProjectId(),
			req.Msg.GetChannelId(), req.Msg.GetBeforeSequence(), limit)
		if err == nil {
			err = s.board.fillPostModels(ctx, tx, response.Posts)
		}
		return err
	})
	if err != nil {
		return nil, writeError(err)
	}
	if !found {
		return nil, publicError(codeNotFound, "The channel was not found.")
	}
	return connect.NewResponse(response), nil
}

// CreatePost writes a post of the owner. It wakes the agent addressees by the same rule as an
// agent's post.
func (s *Service) CreatePost(ctx context.Context, req *connect.Request[webv1.CreatePostRequest]) (*connect.Response[webv1.CreatePostResponse], error) {
	msg := req.Msg
	if !validID(msg.GetProjectId()) || msg.ChannelId != nil && !validID(msg.GetChannelId()) ||
		msg.ReplyToPostId != nil && !validID(msg.GetReplyToPostId()) || msg.TaskId != nil && !validID(msg.GetTaskId()) {
		return nil, errInvalidID
	}
	for _, id := range msg.GetToAgentIds() {
		if !validID(id) {
			return nil, errInvalidID
		}
	}
	id, err := s.ownerWrite(ctx, req.Header(), lgtmv1connect.WorkServiceCreatePostProcedure, msg,
		func(ctx context.Context, tx *store.Tx) (string, error) {
			return s.board.ownerCreatePost(ctx, tx, msg)
		})
	if err != nil {
		return nil, err
	}
	post, err := readRecord(ctx, s, id, loadPost)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.CreatePostResponse{Post: post}), nil
}

// SetPostAnswered marks a post answered, or reopens a post that the owner closed.
func (s *Service) SetPostAnswered(ctx context.Context, req *connect.Request[webv1.SetPostAnsweredRequest]) (*connect.Response[webv1.SetPostAnsweredResponse], error) {
	if !validID(req.Msg.GetPostId()) {
		return nil, errInvalidID
	}
	id, err := s.ownerWrite(ctx, req.Header(), lgtmv1connect.WorkServiceSetPostAnsweredProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) (string, error) {
			return s.board.ownerSetPostAnswered(ctx, tx, req.Msg.GetPostId(), req.Msg.GetAnswered())
		})
	if err != nil {
		return nil, err
	}
	post, err := readRecord(ctx, s, id, loadPost)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.SetPostAnsweredResponse{Post: post}), nil
}

func (b *Board) fillPostModels(ctx context.Context, q querier, posts []*webv1.Post) error {
	if b.modelPolicy == nil {
		return nil
	}
	for _, post := range posts {
		var err error
		post.WakeOutcomes, err = b.modelPolicy.WakeOutcomes(ctx, q, post.Id)
		if err != nil {
			return err
		}
	}
	return nil
}
