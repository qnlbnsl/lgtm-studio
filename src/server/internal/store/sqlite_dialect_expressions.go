package store

import (
	"slices"
	"strings"
)

var sqliteExpressions = sqlitePatterns(
	"convert_from(capture,'UTF8')::json->>'script'", "json_extract(cast(capture as text),'$.script')",
	// The token cleanup path needs to distinguish a new account from a
	// replacement. Update first, then let changes() report whether the
	// insert created a row. The caller holds the writer for all three.
	`INSERT INTO github_accounts (login_key, login, connected_at, refused, user_id)
VALUES ($1, $2, clock_timestamp(), false, NULLIF($3::bigint, 0))
ON CONFLICT (login_key, via) DO UPDATE SET
    login = EXCLUDED.login, connected_at = EXCLUDED.connected_at, refused = false,
    user_id = coalesce(EXCLUDED.user_id, github_accounts.user_id)
RETURNING login_key, login, connected_at, refused, xmax = 0`,
	`UPDATE github_accounts SET login=?2, connected_at=lgtm_now(), refused=false,
    user_id=coalesce(nullif(?3,0),user_id) WHERE login_key=?1 AND via='token';
   INSERT INTO github_accounts(login_key,login,connected_at,refused,user_id)
    VALUES (?1,?2,lgtm_now(),false,nullif(?3,0)) ON CONFLICT(login_key,via) DO NOTHING;
   SELECT login_key,login,connected_at,refused,changes()=1 FROM github_accounts WHERE login_key=?1 AND via='token'`,

	// Use the target table's unqualified columns in RETURNING.
	"returning t.id, t.project_id, t.sprint_id, s.repository_id", "returning id,project_id,sprint_id,(select repository_id from sprints where sprints.id=tasks.sprint_id)",
	"returning a.id", "returning id",
	"returning i.id", "returning id",
	"returning s.size_bytes, s.sha256", "returning size_bytes,sha256",
	"returning a.last_turn, a.thread_revision, held.active_turn", "returning last_turn,thread_revision,(select active_turn from held)",
	"returning old.terminal_dialog_shown, $2::integer = $4::integer AND old.terminal_state <> $4::integer", "returning (select terminal_dialog_shown from old), ?2=?4 and (select terminal_state from old)<>?4",

	// The test evidence maps are keyed by file names. A path can contain
	// dots and quotes, so use equality on json_each keys, never a JSON path.
	// The scalar subquery loses SQLite's JSON subtype. Restore it before
	// aggregating each leg, or the board receives a quoted string instead
	// of an object of test outcomes. An empty PostgreSQL aggregate is null.
	`CASE WHEN r.test_files ? l.suite_key THEN
	    (SELECT jsonb_object_agg(i.item, i.outcome) FROM test_results i
	     WHERE i.run_id = r.id AND i.suite_key = l.suite_key AND i.os = l.os)
	 END`,
	`json(case when exists (select 1 from json_each(r.test_files) suites where suites.key=l.suite_key)
	     then (select nullif(json_group_object(i.item,i.outcome),'{}') from test_results i
	       where i.run_id=r.id and i.suite_key=l.suite_key and i.os=l.os) end)`,
	"jsonb_object_agg", "json_group_object",
	"jsonb_each", "json_each",
	"encode(l.source_sha256,'hex')", "lower(hex(l.source_sha256))",
	"r.logic_hashes->>p.source_path", "(select value from json_each(r.logic_hashes) where key=p.source_path)",
	"r.logic_hashes->>l.source_path", "(select value from json_each(r.logic_hashes) where key=l.source_path)",
	"r.selection->'Logic' ? p.source_path", "exists (select 1 from json_each(r.selection,'$.Logic') where value=p.source_path)",
	"l.selection->'Tests' ? h.key", "exists (select 1 from json_each(l.selection,'$.Tests') where value=h.key)",
	"r.test_files ? l.suite_key", "exists (select 1 from json_each(r.test_files) suites where suites.key = l.suite_key)",
	"lateral jsonb_each_text(t.frozen_tests)", "json_each(t.frozen_tests)",
	"r.test_hashes->>f.key", "(select hashes.value from json_each(r.test_hashes) hashes where hashes.key = f.key)",
	"frozen_tests || $2::jsonb", "json_patch(frozen_tests,?2)",
	"unnest($3::text[]) platforms(os)", "(select value as os from json_each(?3)) platforms",
	"unnest($4::text[]) expected(item)", "(select value as item from json_each(?4)) expected",
	"unnest($3::text[]) names(item)", "(select value as item from json_each(?3)) names",

	// A null suite selects the entire suite. An absent suite selects
	// nothing. Compare keys directly so dots in suite names are literal.
	`s.selection->'Suites'->f.suite_key = 'null'::jsonb OR s.selection->'Suites'->f.suite_key ? f.item`,
	`exists (select 1 from json_each(cast(s.selection as text), '$.Suites') suite
        where suite.key = f.suite_key and (suite.type='null' or
        exists (select 1 from json_each(suite.value) selected where selected.value=f.item)))`,
	"r.selection->'Uncovered'", "cast(r.selection as text) -> 'Uncovered'",
	"select unnest(paths) as name from merges", "select path.value as name from merges join json_each(merges.paths) path",
	"select unnest(changed_paths) from scoped s", "select path.value from scoped s join json_each(s.changed_paths) path",
	// Use keyed JSON rows to preserve array order and align parallel arrays.
	"array_remove(ARRAY[c.member_a, c.member_b], '')", "(select json_group_array(value) from json_each(json_array(c.member_a,c.member_b)) where value is not '')",
	"array_remove(sprint_ids, $2)", "(select json_group_array(value) from json_each(sprint_ids) where value is not ?2)",
	"select unnest($2::text[])", "select value from json_each(?2)",
	"select unnest(t.depends_on) from tasks t join reach r on t.id = r.id", "select deps.value from tasks t join reach r on t.id=r.id join json_each(t.depends_on) deps",
	"array_agg(DISTINCT root)", "json_group_array(distinct roots.value)",
	"unnest(root_commits) AS root", "json_each(root_commits) roots",
	"unnest(trigger_lines) line where line like", "json_each(trigger_lines) line where line.value like",
	"number - 1, item FROM unnest($2::text[]) WITH ORDINALITY AS parts(item, number)", "key,value from json_each(?2)",
	"unnest($2::text[], $3::bigint[], $4::bigint[]) AS m(channel_id, low, high)",
	"(select j.value as channel_id, json_extract(?3,'$[' || j.key || ']') as low, json_extract(?4,'$[' || j.key || ']') as high from json_each(?2) j) m",
	"a, s, n FROM unnest($2::text[], $3::text[], $4::bigint[]) AS t (a, s, n)",
	"j.value, json_extract(?3,'$[' || j.key || ']'), json_extract(?4,'$[' || j.key || ']') from json_each(?2) j where true",
	"(EXCLUDED.durations_ms || test_item_history.durations_ms)[1:5]",
	`(select json_group_array(value) from (
    select value from json_each(excluded.durations_ms)
    union all select value from json_each(test_item_history.durations_ms) limit 5))`,

	// Lateral joins that pick one row can use a correlated key lookup.
	"JOIN LATERAL (SELECT machine_id, resolved_path FROM repository_folders WHERE repository_id = r.id ORDER BY id LIMIT 1) f ON true",
	"join repository_folders f on f.id=(select id from repository_folders where repository_id=r.id order by id limit 1)",
	"JOIN LATERAL (SELECT m.scope, m.revision FROM mockup_revisions m WHERE m.scope = 'project:' || p.id ORDER BY m.revision DESC LIMIT 1) m ON true",
	"join mockup_revisions m on m.scope='project:' || p.id and m.revision=(select max(revision) from mockup_revisions where scope='project:' || p.id)",
	"JOIN LATERAL (SELECT ev.number, ev.at FROM task_events ev WHERE ev.task_id = t.id AND ev.kind IN ($4, $5) ORDER BY ev.number DESC LIMIT 1) e ON true",
	"join task_events e on e.task_id=t.id and e.number=(select max(number) from task_events where task_id=t.id and kind in (?4,?5))",
	`JOIN LATERAL (
    SELECT count(*) FILTER (WHERE r.outcome = ANY($2)) AS failed, count(*) AS done, sum(r.duration_ms)::bigint AS total
    FROM test_results r WHERE r.run_id = l.run_id AND r.suite_key = l.suite_key AND r.os = l.os) a ON true`,
	`join (select run_id,suite_key,os,count(*) filter(where outcome in (select value from json_each(?2))) as failed,
       count(*) as done,sum(duration_ms) as total from test_results where run_id in (select value from json_each(?1))
       group by run_id,suite_key,os) a on a.run_id=l.run_id and a.suite_key=l.suite_key and a.os=l.os`,

	// These table locks are already held by BEGIN IMMEDIATE.
	"LOCK TABLE web_sessions IN SHARE ROW EXCLUSIVE MODE", "select 1",
	"LOCK TABLE usage_turns IN SHARE ROW EXCLUSIVE MODE", "select 1",
	"LOCK TABLE workflow_folder IN SHARE ROW EXCLUSIVE MODE", "select 1",
	"LOCK TABLE projects,repositories,machines,harness_choices,harness_settings,sign_ins,sign_in_machines,usage_accounts,usage_limits,usage_sign_in_accounts IN SHARE MODE", "select 1",
	"select from", "select 1 from",
	"commit", `"commit"`,
	"collate \"C\"", "collate binary",
	"clock_timestamp()", "lgtm_now()",
	"statement_timestamp()", "(select lgtm_now())",
	"greatest", "lgtm_greatest", "least", "lgtm_least",
	"bool_or", "max", "bool_and", "min",
	"cardinality", "json_array_length", "array_agg(harnesses)", "json_group_array(lgtm_base64(harnesses))",
	"array_agg", "json_group_array",
	"order by created_at desc, id desc offset $2", "order by created_at desc, id desc limit -1 offset ?2",
	"conflicted_paths = '{}'", "conflicted_paths = '[]'",
	// The server passes unmet needs as encoded JSON bytes. SQLite stores
	// JSON text separately from opaque protobuf blobs.
	`INSERT INTO test_legs (run_id, suite_key, os, position, state, unmet, suite_budget_ms, test_budget_ms)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
	`insert into test_legs(run_id,suite_key,os,position,state,unmet,suite_budget_ms,test_budget_ms)
 values (?1,?2,?3,?4,?5,json(cast(?6 as text)),?7,?8)`,
	"set unmet = $4", "set unmet = json(cast(?4 as text))",
	"$5::jsonb", "json(cast(?5 as text))", "'[]'::jsonb", "'[]'",
	"md5(checkout_path) = md5($2)", "checkout_path = ?2",
	"left(a.name, 16)", "substr(a.name, 1, 16)",
	"left(key, length($1))", "substr(key, 1, length(?1))",
	"starts_with(i.text, $3)", "instr(i.text, ?3) = 1",
	"starts_with(text, $3)", "instr(text, ?3) = 1",
	"right(i.text, length(", "substr(i.text, -length(",
	"right(text, length(", "substr(text, -length(",
	"substring(data FROM 1 FOR $2)", "substr(data,1,?2)",
	"i.output || substring($3::bytea for $4 - octet_length(i.output))", "cast(i.output || substr(?3,1,?4 - length(i.output)) as blob)",
	"position(convert_to($2, 'UTF8') in r.reply)", "instr(r.reply,cast(?2 as blob))",
	"position(convert_to($2, 'UTF8') in payload)", "instr(payload,cast(?2 as blob))",
	"encode(sha256(convert_to(p.id, 'UTF8')), 'hex')", "lgtm_sha256(p.id)",
	"encode(sha256(convert_to(id, 'UTF8')), 'hex')", "lgtm_sha256(id)",
	`E'\n\n'`, "char(10,10)",
	// SQLite's built-in lower handles only ASCII. Report searches must also match accented letters.
	"lower(agent_id || ' ' || project_id", "lgtm_lower(agent_id || ' ' || project_id",
	"string_agg", "group_concat",
	"date_trunc('week', ended_at AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'", "date(substr(ended_at,1,10), '-6 days','weekday 1') || ' 00:00:00.000000000'",
	"(extract(epoch FROM (r.finished_at - r.started_at)) * 1000)::bigint", "cast(round(lgtm_elapsed(r.finished_at,r.started_at)/1000.0) as integer)",
	"(extract(epoch FROM (clock_timestamp() - j.sent_at)) * 1000)::bigint", "cast(round(lgtm_elapsed(lgtm_now(),j.sent_at)/1000.0) as integer)",
	"ceil(extract(epoch FROM terminal_waiting_since + $3::bigint * interval '1 microsecond' - clock_timestamp()) * 1000000)::bigint", "lgtm_elapsed(terminal_waiting_since,lgtm_now()) + ?3",
	"order by sum(tokens) desc", "order by length(lgtm_total(tokens)) desc, lgtm_total(tokens) desc",
	"sum(tokens)", "lgtm_total(tokens)",
	"sum(priced_tokens)", "lgtm_total(priced_tokens)",
	"round(sum(cost_pico_usd) / 1000000)", "lgtm_micros(cost_pico_usd)",
)

func sqliteInterval(t []string) (int, string) {
	if len(t) < 2 {
		return 0, ""
	}
	switch {
	case t[1] == "::interval":
		return 2, t[0]
	case t[0] == "interval":
		return 2, t[1]
	case t[0] == "make_interval" && len(t) >= 6:
		if n := sqliteEnd(t[1:]); n >= 5 {
			switch t[2] {
			case "hours":
				return n + 1, t[4] + " * 3600000000"
			case "secs":
				return n + 1, t[4] + " * 1000000"
			}
		}
	case t[0] == "(" && len(t) >= 7 && t[4] == "interval" && t[6] == ")":
		return 7, t[1]
	case t[0] == "case":
		if i := slices.Index(t, "end"); i > 0 && slices.Contains(t[:i], "interval") {
			return i + 1, strings.ReplaceAll(sqliteRender(t[:i+1]), "interval '", "'")
		}
	}
	i := 1
	if t[1] == "::double" {
		i = 3
	} else if t[1] == "::bigint" {
		i = 2
	}
	if len(t) > i+2 && t[i] == "*" && t[i+1] == "interval" {
		switch t[i+2] {
		case "'1 microsecond'":
			return i + 3, t[0]
		case "'1 second'":
			return i + 3, t[0] + " * 1000000"
		}
	}
	return 0, ""
}
