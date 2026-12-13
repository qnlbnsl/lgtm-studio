package store

import "slices"

// SQLite can return changed rows, but cannot feed RETURNING into another
// query. The driver runs these statements in order on the same transaction
// and returns rows from the last one. changes() counts just the previous
// write, excluding any triggers. This matters for conditional updates that
// might not find a row. Keep the original predicates on the writes.
func sqliteWriteCTE(t []string) []string {
	if len(t) < 5 || t[2] != "as" || t[3] != "(" {
		return t
	}
	end := sqliteEnd(t[3:]) + 3
	if end <= 4 || end >= len(t) {
		return t
	}
	if t[1] == "latest" || t[1] == "previous" {
		return sqlitePropertyCTE(t)
	}
	body, tail := t[4:end-1], t[end:]
	before, returned, hasRows := sqliteCut(body, "returning")
	if len(body) == 0 {
		return t
	}
	if t[1] == "merged" && len(body) > 3 && body[0] == "insert" && body[2] == "test_base_merges" && hasRows {
		// Only the row just inserted can advance progress. A replay which hit
		// ON CONFLICT DO NOTHING must leave the existing watermark alone.
		return slices.Concat(before, sqliteTokens("; WITH merged AS (SELECT"), returned,
			sqliteTokens("FROM test_base_merges WHERE changes()=1 AND rowid=last_insert_rowid())"), tail)
	}
	if t[1] != "note" && t[1] != "held" && t[1] != "old" && t[1] != "candidates" && body[0] != "update" {
		return t
	}
	switch t[1] {
	case "next", "certified":
		if len(body) < 2 || !hasRows || (t[1] == "next" && body[1] != "agents") || (t[1] == "certified" && body[1] != "test_runs") {
			return t
		}
		// A single row identified by $1 supplies the updated agent
		// revision or certified test run to the next statement.
		return slices.Concat(before, []string{";", "with", t[1], "as", "(", "select"}, returned,
			[]string{"from", body[1]}, sqliteTokens("WHERE id=$1 AND changes()=1)"), tail)
	case "note":
		// Sign-in renewal edits the latest existing note of a given kind.
		if len(tail) < 5 || tail[0] != "," || tail[1] != "next" {
			return t
		}
		// The note lookup stays valid because only the agent changes
		// before the final statement.
		next := sqliteWriteCTE(slices.Concat([]string{"with"}, tail[1:]))
		write, read, ok := sqliteCut(next, ";")
		if !ok || len(read) < 2 || read[0] != "with" {
			return t
		}
		return slices.Concat(t[:end], write, []string{";"}, t[:end], []string{","}, read[1:])
	case "held", "old":
		// Materialize the old values before the update. SQLite RETURNING
		// cannot directly name columns from an UPDATE FROM source.
		return slices.Concat(t[:3], []string{"materialized"}, t[3:])
	case "rebound":
		// Move the thread items before updating the waiting messages which
		// determine the set. Their start IDs no longer match afterwards.
		_, predicate, filtered := sqliteCut(before, "where")
		if !hasRows || !filtered || body[1] != "agent_waiting_messages" {
			return t
		}
		return slices.Concat(t[:4], []string{"select"}, returned, sqliteTokens("FROM agent_waiting_messages WHERE"), predicate, []string{")"}, tail, []string{";"}, before)
	case "cleared", "carriers":
		return slices.Concat(before, []string{";"}, tail)
	case "archived":
		rest := slices.Index(tail, "or")
		if rest < 0 || !hasRows {
			return t
		}
		return slices.Concat(before, sqliteTokens("; SELECT changes()>0"), tail[rest:])
	case "retired":
		// The feed only needs IDs inside the history window. Retire the
		// others first, then return exactly the newly retired visible IDs.
		_, visible, filtered := sqliteCut(tail, "where")
		if !filtered || !hasRows {
			return t
		}
		return slices.Concat(before, sqliteTokens("and not"), []string{"("}, visible, []string{")", ";"}, before, []string{"and"}, visible, []string{"returning"}, returned)
	case "candidates":
		// This bounded sweep needs both the count and high key of a batch.
		// Snapshot the keys on the writer connection before stamping them.
		if len(tail) < 5 || tail[0] != "," || tail[1] != "stamped" || tail[3] != "(" {
			return t
		}
		stampEnd := 3 + sqliteEnd(tail[3:])
		if stampEnd <= 4 || stampEnd >= len(tail) {
			return t
		}
		stamp, _, ok := sqliteCut(tail[4:stampEnd-1], "returning")
		if !ok || len(stamp) < 2 || stamp[0] != "update" || stamp[1] != "folder_operations" {
			return t
		}
		return slices.Concat(sqliteTokens(`CREATE TEMP TABLE IF NOT EXISTS lgtm_stamped(id TEXT PRIMARY KEY);
    DELETE FROM temp.lgtm_stamped;
    INSERT INTO temp.lgtm_stamped`), body,
			sqliteTokens("; WITH candidates AS (SELECT id FROM temp.lgtm_stamped)"), stamp,
			sqliteTokens("; WITH stamped AS (SELECT id FROM temp.lgtm_stamped)"), tail[stampEnd:])
	}
	return t
}

func sqliteCut(t []string, word string) ([]string, []string, bool) {
	if i := slices.Index(t, word); i >= 0 {
		return t[:i], t[i+1:], true
	}
	return t, nil, false
}

// Property checks need the latest admitted proof for each statement and
// source file. Rank only the eligible proofs before joining later runs.
func sqlitePropertyCTE(tokens []string) []string {
	prefix := sqliteTokens("SELECT DISTINCT ON (p.statement_number, p.source_path)")
	if len(tokens) <= 4+len(prefix) || !slices.Equal(tokens[4:4+len(prefix)], prefix) {
		return tokens
	}
	end := 3 + sqliteEnd(tokens[3:])
	if end <= 4+len(prefix) {
		return tokens
	}
	body := tokens[4+len(prefix) : end-1]
	columns, from, ok := sqliteCut(body, "from")
	if !ok {
		return tokens
	}
	sources, order, ok := sqliteCut(from, "order")
	if !ok {
		return tokens
	}
	tail := tokens[end:]
	// For each proof select the latest accepted task that touched its file.
	// A missing task must contribute no row, even if the hash is null.
	if i := slices.Index(tail, "lateral"); i > 1 && tail[i-2] == "cross" && tail[i-1] == "join" && i+1 < len(tail) {
		n := sqliteEnd(tail[i+1:])
		if n < 2 || i+n+2 > len(tail) {
			return tokens
		}
		_, joins, found := sqliteCut(tail[i+2:i+n], "from")
		if !found {
			return tokens
		}
		tail = slices.Concat(tail[:i-2], sqliteTokens("JOIN test_runs next ON next.id = (SELECT r.id FROM"), joins, sqliteTokens(")"), tail[i+n+2:])
		for j, t := range tail {
			if t == "next.hash" {
				tail[j] = "(select value from json_each(next.logic_hashes) where key=p.source_path)"
			}
		}
	}
	return slices.Concat(tokens[:4], sqliteTokens("SELECT * FROM (SELECT"), columns, sqliteTokens(",row_number() OVER (PARTITION BY p.statement_number,p.source_path ORDER"), order, sqliteTokens(") AS proof_rank FROM"), sources, sqliteTokens(") WHERE proof_rank=1)"), tail)
}
