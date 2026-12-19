package board

import (
	"context"
	"errors"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

// The channels of a project's Message board.
//
// Each lead's team has a channel: the lead, the workers that it started, and the owner. A direct
// channel holds two agents, or one agent and the owner. The project lead and its team leads share
// the project's Leads channel. The owner is a member of every channel. A channel is made when it is
// first needed: by the first post that it holds, by TeamChanged, or by the start of a team lead.

// The topics of the change feed that the Message board records, both scoped by the project.
const (
	topicChannels = "channels"
	topicPosts    = "posts"
)

// The kinds of a channel, as the table stores them.
const (
	channelTeam   = int32(webv1.ChannelKind_CHANNEL_KIND_TEAM)
	channelDirect = int32(webv1.ChannelKind_CHANNEL_KIND_DIRECT)
	channelLeads  = int32(webv1.ChannelKind_CHANNEL_KIND_LEADS)
)

// ownerReader is the reader of the owner's read marks, and the second member of a direct channel
// that the owner shares with one agent.
const ownerReader = ""

// channelRow is a channel as the Message board's rules read it.
type channelRow struct {
	ID        string
	ProjectID string
	Kind      int32
	Name      string
	LeadID    string
	MemberA   string
	MemberB   string
	Archived  bool
}

const channelRowSelect = `
SELECT id, project_id, kind, name, coalesce(lead_agent_id, ''), coalesce(member_a, ''), coalesce(member_b, ''), archived
FROM (SELECT c.* FROM channels c JOIN projects p ON p.id = c.project_id AND NOT p.deleted) AS channels`

func scanChannelRow(row pgx.Row) (channelRow, error) {
	var c channelRow
	err := row.Scan(&c.ID, &c.ProjectID, &c.Kind, &c.Name, &c.LeadID, &c.MemberA, &c.MemberB, &c.Archived)
	return c, err
}

// readChannel reads a channel of a project. It returns found false when the project has no such
// channel.
func readChannel(ctx context.Context, q querier, projectID, channelID string) (channelRow, bool, error) {
	if !validID(channelID) {
		return channelRow{}, false, nil
	}
	c, err := scanChannelRow(q.QueryRow(ctx, channelRowSelect+" WHERE id = $1 AND ($2 = '' OR project_id = $2)",
		channelID, projectID))
	if errors.Is(err, pgx.ErrNoRows) {
		return c, false, nil
	}
	return c, err == nil, err
}

// teamOf returns the lead whose team an agent belongs to: the lead itself, or the lead that started
// a worker. A team lead leads its own team.
func teamOf(a Agent) string {
	if a.IsLead() {
		return a.ID
	}
	return a.LeadID
}

// leadOf returns the lead that an agent posts to: the lead that started a worker, or the project
// lead of a team lead. A project lead has none.
func leadOf(a Agent) string {
	if a.IsLead() && a.Role != roleTeamLead {
		return ""
	}
	return a.LeadID
}

// reaches reports whether an agent may address another one: an agent of its own team, or, for a
// lead, another lead of the project, through the Leads channel.
func reaches(from, to Agent) bool {
	return !to.isChat() && to.ProjectID == from.ProjectID && (teamOf(to) == teamOf(from) || from.IsLead() && to.IsLead())
}

// toOtherLeads reports whether a lead's post goes to other leads only, so that it belongs in the
// project's Leads channel.
func toOtherLeads(ctx context.Context, q querier, caller Agent, to []string) (bool, error) {
	if !caller.IsLead() || len(to) == 0 {
		return false, nil
	}
	for _, id := range to {
		agent, err := ReadAgent(ctx, q, id)
		if err != nil {
			return false, err
		}
		if !agent.IsLead() {
			return false, nil
		}
	}
	return true, nil
}

// leadsChannel returns the channel of a project's leads, and makes it when it does not exist yet.
// The caller's write holds the lock of the project's machine.
func leadsChannel(ctx context.Context, tx *store.Tx, projectID string) (channelRow, error) {
	c, saved, err := findLeadsChannel(ctx, tx, projectID)
	if err != nil || saved {
		return c, err
	}
	return c, saveChannel(ctx, tx, c)
}

// findLeadsChannel returns the channel of a project's leads, with saved true. When the channel does
// not exist yet, it returns the channel that saveChannel would make, with saved false, and writes
// nothing.
func findLeadsChannel(ctx context.Context, q querier, projectID string) (channelRow, bool, error) {
	c, err := scanChannelRow(q.QueryRow(ctx, channelRowSelect+" WHERE kind = 3 AND project_id = $1", projectID))
	if err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return c, err == nil, err
	}
	return defaultLeadsChannel(projectID), false, nil
}

// A new Leads channel uses the project's identifier so a watch can address it before the first post.
func defaultLeadsChannel(projectID string) channelRow {
	return channelRow{ID: projectID, ProjectID: projectID, Kind: channelLeads, Name: "Leads"}
}

// teamChannel returns the channel of a lead's team, and makes it when it does not exist yet. The
// caller's write holds the lock of the project's machine.
func teamChannel(ctx context.Context, tx *store.Tx, projectID, leadID string) (channelRow, error) {
	c, saved, err := findTeamChannel(ctx, tx, projectID, leadID)
	if err != nil || saved {
		return c, err
	}
	return c, saveChannel(ctx, tx, c)
}

// findTeamChannel returns the channel of a lead's team as findLeadsChannel does.
func findTeamChannel(ctx context.Context, q querier, projectID, leadID string) (channelRow, bool, error) {
	c, err := scanChannelRow(q.QueryRow(ctx, channelRowSelect+" WHERE kind = 1 AND lead_agent_id = $1", leadID))
	if err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return c, err == nil, err
	}
	lead, err := ReadAgent(ctx, q, leadID)
	if err != nil {
		return channelRow{}, false, err
	}
	id, err := store.NewID()
	if err != nil {
		return channelRow{}, false, err
	}
	name := "Team of " + lead.Name
	if lead.Role == roleTeamLead {
		var teamName string
		if err := q.QueryRow(ctx, "SELECT name FROM teams WHERE id=$1 AND project_id=$2", leadID, projectID).Scan(&teamName); err == nil {
			name = teamName
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return channelRow{}, false, err
		}
	}
	return channelRow{ID: id, ProjectID: projectID, Kind: channelTeam, Name: name, LeadID: leadID}, false, nil
}

// directChannel returns the direct channel of an agent and another agent, or of an agent and the
// owner when other is nil, and makes it when it does not exist yet. The caller's write holds the
// lock of the project's machine.
func directChannel(ctx context.Context, tx *store.Tx, projectID string, one Agent, other *Agent) (channelRow, error) {
	c, saved, err := findDirectChannel(ctx, tx, projectID, one, other)
	if err != nil || saved {
		return c, err
	}
	return c, saveChannel(ctx, tx, c)
}

// findDirectChannel returns the direct channel of two agents, or of an agent and the owner, as
// findLeadsChannel does.
func findDirectChannel(ctx context.Context, q querier, projectID string, one Agent, other *Agent) (channelRow, bool, error) {
	a, b, name := one.ID, ownerReader, one.Name+" and the owner"
	if other != nil {
		first, second := one, *other
		if second.ID < first.ID {
			first, second = second, first
		}
		a, b, name = first.ID, second.ID, first.Name+" and "+second.Name
	}
	c, err := scanChannelRow(q.QueryRow(ctx, channelRowSelect+
		" WHERE kind = 2 AND project_id = $1 AND member_a = $2 AND member_b = $3", projectID, a, b))
	if err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return c, err == nil, err
	}
	id, err := store.NewID()
	if err != nil {
		return channelRow{}, false, err
	}
	return channelRow{ID: id, ProjectID: projectID, Kind: channelDirect, Name: cut(name, 512), MemberA: a, MemberB: b}, false, nil
}

// saveChannel makes a channel that a find function returned unsaved. A team channel stores its
// lead, and a direct channel its two members, the second of which is empty for the owner; the
// other columns of a kind stay NULL.
func saveChannel(ctx context.Context, tx *store.Tx, c channelRow) error {
	var leadID, memberA, memberB *string
	switch c.Kind {
	case channelTeam:
		leadID = &c.LeadID
	case channelDirect:
		memberA, memberB = &c.MemberA, &c.MemberB
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO channels (id, project_id, kind, name, lead_agent_id, member_a, member_b) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		c.ID, c.ProjectID, c.Kind, c.Name, leadID, memberA, memberB); err != nil {
		return err
	}
	return recordChannel(tx, c.ProjectID, c.ID)
}

// agentMembers returns the agents of a channel: the lead of a team channel first, then the workers
// that it started in the order of their identifiers; the project lead and then its team leads of
// the Leads channel; or the agents of a direct channel. A team lead belongs to its own team's
// channel, not to the project lead's.
func agentMembers(ctx context.Context, q querier, c channelRow) ([]string, error) {
	if c.Kind == channelLeads {
		rows, err := q.Query(ctx, `
SELECT a.id FROM agents a JOIN projects p ON p.id = a.project_id AND NOT p.deleted
WHERE a.project_id = $1 AND a.role IN ('lead', 'team_lead') ORDER BY a.role <> 'lead', a.id`, c.ProjectID)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowTo[string])
	}
	if c.Kind != channelTeam {
		members := []string{c.MemberA}
		if c.MemberB != ownerReader {
			members = append(members, c.MemberB)
		}
		return members, nil
	}
	rows, err := q.Query(ctx, `
SELECT id FROM agents WHERE id = $1 OR (started_by_agent_id = $1 AND role IN ('explorer', 'builder', 'test_writer', 'reviewer'))
ORDER BY id <> $1, id`, c.LeadID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// canRead reports whether an agent is a member of a channel.
func canRead(c channelRow, a Agent) bool {
	switch c.Kind {
	case channelTeam:
		return c.ProjectID == a.ProjectID && c.LeadID == teamOf(a)
	case channelDirect:
		return c.MemberA == a.ID || c.MemberB == a.ID
	case channelLeads:
		return c.ProjectID == a.ProjectID && a.IsLead()
	}
	return false
}

// readableChannels is the condition on a channel c that the agent $2 of team $3 reads it. A lead
// leads its own team, so $3 equals $2 for a lead, which reads the Leads channel of its project.
const readableChannels = `((c.kind = 1 AND c.lead_agent_id = $3) OR (c.kind = 2 AND $2 IN (c.member_a, c.member_b))
    OR (c.kind = 3 AND $3 = $2))`

// recordChannel records a change of a channel for WatchChannels.
func recordChannel(tx *store.Tx, projectID, channelID string) error {
	return tx.RecordOnce(store.ChangeRef{Topic: topicChannels, Scope: projectID, Key: channelID, Change: store.Saved})
}

// TeamChanged makes the channel of an agent's team when it does not exist yet, and records a
// change of the channel, so that the website shows a new worker among its members. The Teams part
// calls it in the write that starts a lead or a worker. The write holds the lock of the agent's
// machine.
func TeamChanged(ctx context.Context, tx *store.Tx, agentID string) error {
	agent, err := ReadAgent(ctx, tx, agentID)
	if err != nil {
		return err
	}
	lead := teamOf(agent)
	if lead == "" {
		return nil
	}
	c, err := teamChannel(ctx, tx, agent.ProjectID, lead)
	if err != nil {
		return err
	}
	return recordChannel(tx, agent.ProjectID, c.ID)
}

// The records of WorkService.

const channelSelect = `
SELECT c.id, c.project_id, c.kind, c.name, c.lead_agent_id, c.last_post_at, c.archived,
    (SELECT count(*) FROM posts p WHERE p.channel_id = c.id AND p.author_agent_id IS NOT NULL
        AND p.sequence > coalesce((SELECT r.sequence FROM channel_reads r WHERE r.channel_id = c.id AND r.reader = ''), 0)),
    (SELECT count(*) FROM posts p WHERE p.channel_id = c.id AND p.status = 2),
    CASE WHEN c.kind = 1 THEN ARRAY(
        SELECT a.id FROM agents a
        WHERE a.id = c.lead_agent_id OR (a.started_by_agent_id = c.lead_agent_id AND a.role IN ('explorer', 'builder', 'test_writer', 'reviewer'))
        ORDER BY a.id <> c.lead_agent_id, a.id)
    WHEN c.kind = 3 THEN ARRAY(
        SELECT a.id FROM agents a WHERE a.project_id = c.project_id AND a.role IN ('lead', 'team_lead')
        ORDER BY a.role <> 'lead', a.id)
    ELSE array_remove(ARRAY[c.member_a, c.member_b], '') END
FROM channels c JOIN projects p ON p.id = c.project_id AND NOT p.deleted`

// listChannels reads the channels that match a condition on c, with the owner's unread count, the
// posts that wait for a reply, and the members.
func listChannels(ctx context.Context, q querier, where string, args ...any) ([]*webv1.Channel, error) {
	rows, err := q.Query(ctx, channelSelect+" WHERE "+where+" ORDER BY c.created_at, c.id", args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*webv1.Channel, error) {
		var c webv1.Channel
		var kind int32
		var last *time.Time
		var unread, waiting int64
		err := row.Scan(&c.Id, &c.ProjectId, &kind, &c.Name, &c.LeadAgentId, &last, &c.Archived, &unread, &waiting,
			&c.MemberAgentIds)
		c.Kind, c.OwnerUnread, c.Waiting = webv1.ChannelKind(kind), uint32(unread), uint32(waiting)
		if last != nil {
			c.LastPostAt = timestamppb.New(*last)
		}
		return &c, err
	})
}

func loadChannel(ctx context.Context, q querier, id string) (*webv1.Channel, bool, error) {
	channels, err := listChannels(ctx, q, "c.id = $1", id)
	if err != nil || len(channels) == 0 {
		return nil, false, err
	}
	return channels[0], true, nil
}

// ownerMarkChannelRead sets the owner's read mark of a channel. A mark never moves back, and a
// mark past the channel's newest post stops at that post.
func (b *Board) ownerMarkChannelRead(ctx context.Context, tx *store.Tx, channelID string, sequence uint64) (string, error) {
	c, found, err := readChannel(ctx, tx, "", channelID)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ownerError{codeNotFound, "The channel was not found."}
	}
	if _, found, err := b.lockProject(ctx, tx, c.ProjectID, false); err != nil {
		return "", err
	} else if !found {
		return "", ownerError{codeNotFound, "The project was not found."}
	}
	if sequence > 1<<62 {
		sequence = 1 << 62
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO channel_reads (channel_id, reader, sequence)
SELECT id, '', LEAST($2::bigint, last_sequence) FROM channels WHERE id = $1
ON CONFLICT (channel_id, reader) DO UPDATE SET sequence = GREATEST(channel_reads.sequence, EXCLUDED.sequence)`,
		c.ID, int64(sequence)); err != nil {
		return "", err
	}
	return c.ID, recordChannel(tx, c.ProjectID, c.ID)
}

// ownerChannels includes the project's empty Leads channel before its first write.
func ownerChannels(ctx context.Context, tx *store.ReadTx, projectID string) ([]*webv1.Channel, error) {
	channels, err := listChannels(ctx, tx, "c.project_id = $1", projectID)
	if err != nil || slices.ContainsFunc(channels, func(c *webv1.Channel) bool {
		return c.GetKind() == webv1.ChannelKind_CHANNEL_KIND_LEADS
	}) {
		return channels, err
	}
	c := defaultLeadsChannel(projectID)
	members, err := agentMembers(ctx, tx, c)
	if err != nil || len(members) == 0 {
		return channels, err
	}
	return append(channels, &webv1.Channel{
		Id: c.ID, ProjectId: projectID, Kind: webv1.ChannelKind_CHANNEL_KIND_LEADS, Name: c.Name, MemberAgentIds: members,
	}), nil
}

// WatchChannels sends every channel of a project, then each change.
func (s *Service) WatchChannels(ctx context.Context, req *connect.Request[webv1.WatchChannelsRequest], stream *connect.ServerStream[webv1.WatchChannelsResponse]) error {
	projectID := req.Msg.GetProjectId()
	if !validID(projectID) {
		return errInvalidID
	}
	source := watch.Source[*webv1.Channel]{
		Topic: topicChannels, Scope: projectID,
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*webv1.Channel, error) {
			return ownerChannels(ctx, tx, projectID)
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*webv1.Channel, bool, error) {
			return loadChannel(ctx, tx, id)
		},
	}
	return serveWatch(ctx, s, source, func(m watch.Message[*webv1.Channel]) error {
		response := &webv1.WatchChannelsResponse{Position: &webv1.FeedPosition{Value: uint64(m.Position)}}
		switch {
		case m.Snapshot != nil:
			response.Change = &webv1.WatchChannelsResponse_All{All: &webv1.ChannelList{Channels: m.Snapshot.Records}}
		case m.Saved != nil:
			response.Change = &webv1.WatchChannelsResponse_Saved{Saved: *m.Saved}
		default:
			response.Change = &webv1.WatchChannelsResponse_RemovedId{RemovedId: m.RemovedKey}
		}
		return stream.Send(response)
	})
}

// MarkChannelRead sets the owner's read mark of a channel.
func (s *Service) MarkChannelRead(ctx context.Context, req *connect.Request[webv1.MarkChannelReadRequest]) (*connect.Response[webv1.MarkChannelReadResponse], error) {
	if !validID(req.Msg.GetChannelId()) {
		return nil, errInvalidID
	}
	_, err := s.ownerWrite(ctx, req.Header(), lgtmv1connect.WorkServiceMarkChannelReadProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) (string, error) {
			return s.board.ownerMarkChannelRead(ctx, tx, req.Msg.GetChannelId(), req.Msg.GetSequence())
		})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.MarkChannelReadResponse{}), nil
}
