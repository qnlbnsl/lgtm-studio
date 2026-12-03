package testruns

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type plannedPart struct {
	runnerID              string
	listID                *string
	slots                 int64
	queued, prepare, work int64
	items                 []string
}

func (p plannedPart) duration() int64 {
	return p.prepare + (p.work+p.slots-1)/p.slots
}

// choices for a leg include online fitting runners and charge each for the jobs ahead of it.
func (p *Part) poolChoices(ctx context.Context, tx *store.Tx, job sentJob, excluded string) ([]plannedPart, error) {
	var definitionText string
	if err := tx.QueryRow(ctx, `SELECT definition FROM test_runs WHERE id = $1`, job.RunID).Scan(&definitionText); err != nil {
		return nil, err
	}
	definition, err := ParseDefinition(definitionText)
	if err != nil {
		return nil, err
	}
	suite, found := findSuite(definition, job.SuiteKey)
	if !found {
		return nil, nil
	}
	runners, err := p.readRunners(ctx, tx)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, runner := range runners {
		if runner.ID != excluded && len(unmetNeeds(suite, job.OS, runner)) == 0 {
			ids = append(ids, runner.ID)
		}
	}
	presence, err := p.commands.Presence(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	prep, err := runnerPreparations(ctx, tx, job, ids)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
SELECT j.machine_id, sum(greatest(0, coalesce(nullif(j.planned_ms, 0), $3::bigint) -
       CASE WHEN j.state = 'sent' THEN (extract(epoch FROM (clock_timestamp() - j.sent_at)) * 1000)::bigint ELSE 0 END))::bigint
FROM test_jobs j JOIN test_runs r ON r.id = j.run_id CROSS JOIN test_runs target
WHERE target.id = $1 AND j.machine_id = ANY($2) AND r.finished_at IS NULL
  AND (j.state = 'sent' OR (j.state = 'queued' AND (r.class = 'full', r.created_at, r.id) <=
       (target.class = 'full', target.created_at, target.id)))
GROUP BY j.machine_id`, job.RunID, ids, coldPrepMilliseconds)
	if err != nil {
		return nil, err
	}
	queue, err := pgx.CollectRows(rows, pgx.RowToStructByPos[queuedWork])
	if err != nil {
		return nil, err
	}
	wait := make(map[string]int64, len(queue))
	for _, entry := range queue {
		wait[entry.MachineID] = entry.Milliseconds
	}
	var choices []plannedPart
	for _, runner := range runners {
		seen := presence[runner.ID]
		if !seen.Held || !seen.FactsReceived {
			continue
		}
		choice := plannedPart{runnerID: runner.ID, slots: int64(runner.Slots), queued: wait[runner.ID], prepare: coldPrepMilliseconds}
		if measured, found := prep[runner.ID]; found {
			choice.prepare = int64(measured)
		}
		if runner.ID == job.MachineID && job.Kind == "list" {
			choice.listID = &job.ID
			choice.prepare = 0
		}
		choices = append(choices, choice)
	}
	return choices, nil
}

type queuedWork struct {
	MachineID    string
	Milliseconds int64
}

func planItems(items []string, estimate map[string]int64, fallback int64, choices []plannedPart) {
	timeFor := func(item string) int64 {
		if known, ok := estimate[item]; ok {
			return known
		}
		return fallback
	}
	slices.SortFunc(items, func(a, b string) int {
		if c := cmp.Compare(timeFor(b), timeFor(a)); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	for _, item := range items {
		best := 0
		var bestEnd int64
		for index, choice := range choices {
			end := choice.queued + choice.prepare + (choice.work+timeFor(item)+choice.slots-1)/choice.slots
			if index == 0 || end < bestEnd || (end == bestEnd && len(choices[best].items) == 0 && len(choice.items) != 0) {
				best, bestEnd = index, end
			}
		}
		choices[best].items = append(choices[best].items, item)
		choices[best].work += timeFor(item)
	}
}

func (p *Part) planLeg(ctx context.Context, tx *store.Tx, job sentJob, items []string) error {
	choices, err := p.poolChoices(ctx, tx, job, "")
	if err != nil {
		return err
	}
	// A listing report can arrive as the connection is lost. Keep a queued part so the usual
	// offline handling can dispatch its items after the grace period.
	if len(choices) == 0 {
		choices = []plannedPart{{runnerID: job.MachineID, listID: &job.ID, slots: 1}}
	}
	known, fallback, err := itemEstimates(ctx, tx, job)
	if err != nil {
		return err
	}
	planItems(items, known, fallback, choices)
	for _, choice := range choices {
		if len(choice.items) > 0 {
			if err := insertPart(ctx, tx, job, choice); err != nil {
				return err
			}
		}
	}
	return nil
}

func insertPart(ctx context.Context, tx *store.Tx, job sentJob, part plannedPart) error {
	id, err := store.NewID()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO test_jobs (id, run_id, suite_key, os, kind, machine_id, list_job_id, state, item_count, planned_ms)
VALUES ($1, $2, $3, $4, 'part', nullif($5, ''), $6, 'queued', $7, $8)`,
		id, job.RunID, job.SuiteKey, job.OS, part.runnerID, part.listID, len(part.items), part.duration()); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO test_part_items (job_id, position, item)
SELECT $1, number - 1, item FROM unnest($2::text[]) WITH ORDINALITY AS parts(item, number)`, id, part.items)
	return err
}

// suitePaths treats an unrecognized pattern as a reason to run the whole suite.
func suitePaths(suite Suite, changed []string) []string {
	if len(suite.Paths) == 0 {
		return changed
	}
	var included, excluded []*regexp.Regexp
	for _, pattern := range suite.Paths {
		match, exclude := pathPattern(pattern)
		if match == nil {
			return changed
		}
		if exclude {
			excluded = append(excluded, match)
		} else {
			included = append(included, match)
		}
	}
	var paths []string
	for _, filename := range changed {
		if (len(included) == 0 || matchesPath(included, filename)) && !matchesPath(excluded, filename) {
			paths = append(paths, filename)
		}
	}
	return paths
}

func matchesPath(patterns []*regexp.Regexp, name string) bool {
	return slices.ContainsFunc(patterns, func(pattern *regexp.Regexp) bool { return pattern.MatchString(name) })
}

func pathPattern(pattern string) (*regexp.Regexp, bool) {
	var literal, glob, exclude, icase bool
	pattern = strings.TrimPrefix(pattern, "./")
	if magic, rest, ok := strings.Cut(strings.TrimPrefix(pattern, ":("), ")"); strings.HasPrefix(pattern, ":(") && ok {
		pattern = rest
		for _, flag := range strings.Split(magic, ",") {
			switch strings.TrimSpace(flag) {
			case "top", "":
			case "glob":
				glob = true
			case "literal":
				literal = true
			case "icase":
				icase = true
			case "exclude", "!", "^":
				exclude = true
			default:
				return nil, false
			}
		}
	} else {
		if strings.HasPrefix(pattern, ":!") || strings.HasPrefix(pattern, ":^") {
			exclude, pattern = true, pattern[2:]
		} else if strings.HasPrefix(pattern, ":/") {
			pattern = pattern[2:]
		} else if strings.HasPrefix(pattern, ":") {
			return nil, false
		}
	}
	pattern = strings.Trim(pattern, "/")
	if literal && glob {
		return nil, false
	}
	if pattern == "" || pattern == "." {
		return regexp.MustCompile("^"), exclude
	}
	var expression strings.Builder
	if icase {
		expression.WriteString("(?i)")
	}
	expression.WriteByte('^')
	for i := 0; i < len(pattern); i++ {
		if literal {
			expression.WriteString(regexp.QuoteMeta(pattern[i:]))
			break
		}
		switch pattern[i] {
		case '*':
			if strings.HasPrefix(pattern[i:], "**/") {
				expression.WriteString("(?:.*/)?")
				i += 2
			} else if strings.HasPrefix(pattern[i:], "**") {
				expression.WriteString(".*")
				i++
			} else if glob {
				expression.WriteString("[^/]*")
			} else {
				expression.WriteString(".*")
			}
		case '?':
			if glob {
				expression.WriteString("[^/]")
			} else {
				expression.WriteByte('.')
			}
		case '[':
			end := strings.IndexByte(pattern[i+1:], ']')
			if end < 0 {
				return nil, false
			}
			content := pattern[i+1 : i+1+end]
			if strings.HasPrefix(content, "!") {
				content = "^" + content[1:]
			}
			expression.WriteString("[" + content + "]")
			i += end + 1
		case '\\':
			i++
			if i == len(pattern) {
				return nil, false
			}
			expression.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
		default:
			expression.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
		}
	}
	expression.WriteString("(?:/|$)")
	match, _ := regexp.Compile(expression.String())
	return match, exclude
}
