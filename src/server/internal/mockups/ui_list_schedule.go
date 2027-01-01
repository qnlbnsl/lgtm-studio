package mockups

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Keys can recur in different imports. Only a master in this project's
// inventory can block a screen. Screen-to-screen cycles are never edges.
type uiDependency struct{ project, key string }

type uiMaster struct {
	team   string
	passed bool
}

type uiCandidate struct {
	uiList
	ready, touched, held bool
}

func (l *uiList) applyOrder() {
	for i, v := range l.input.States {
		if script := l.progress.Scripts[v.Key]; script != nil {
			l.input.States[i].Script = script
		}
	}
	if len(l.progress.Order) == 0 {
		return
	}
	states := make([]agentactions.UIState, len(l.input.States))
	for i, j := range l.progress.Order {
		states[i] = l.input.States[j]
	}
	l.input.States = states
}

// Read all outstanding producers, including any backing off after a runner
// disconnect. Otherwise a dependent screen would run and fail prematurely.
func nextUIList(ctx context.Context, tx *store.ReadTx, turns map[string]*uiTurn) (*uiList, error) {
	rows, err := tx.Query(ctx, "SELECT "+listColumns+","+uiListTouched+", ready_at<=clock_timestamp(), "+uiListHeld+`
 FROM ui_lists l WHERE status='queued'
 ORDER BY (staged>0) DESC,(SELECT max(t.last_turn) FROM ui_lists t WHERE t.project_id=l.project_id),
  (SELECT max(t.last_turn) FROM ui_lists t WHERE t.team_id=l.team_id),last_turn,ready_at,id`)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*uiCandidate, error) {
		l := new(uiCandidate)
		err := l.scan(row, &l.touched, &l.ready, &l.held)
		l.ready = l.ready && !l.held
		if err == nil {
			l.applyOrder()
		}
		return l, err
	})
	if err != nil {
		return nil, err
	}
	candidates := slices.DeleteFunc(all, func(l *uiCandidate) bool { turn := turns[l.project]; return turn != nil && turn.running })
	if len(candidates) == 0 {
		return nil, nil
	}
	var keys, projects, checks []string
	for _, l := range candidates {
		projects = append(projects, l.project)
		for _, state := range l.input.States[l.done():] {
			keys = append(keys, state.Key)
			if state.Script == nil {
				checks = append(checks, state.Key)
			}
		}
	}
	rows, err = tx.Query(ctx, `SELECT inventory_project,item_key,inventory_team,checked AND placement_ok AND interaction_ok AND visual_ok FROM ui_items
 WHERE inventory_project=ANY($1) AND item_key=ANY($2) AND route='' AND source_commit<>''`, projects, keys)
	if err != nil {
		return nil, err
	}
	masters := map[uiDependency]uiMaster{}
	for rows.Next() {
		var dep uiDependency
		var owner uiMaster
		if err := rows.Scan(&dep.project, &dep.key, &owner.team, &owner.passed); err != nil {
			rows.Close()
			return nil, err
		}
		masters[dep] = owner
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// A check has no incoming script. Use the stored placements for items
	// being checked beside a queued master, without loading unrelated files.
	saved := map[uiDependency]*pb.UiPageScript{}
	if len(checks) > 0 && len(masters) > 0 {
		rows, err = tx.Query(ctx, `SELECT inventory_project,item_key,capture_script FROM ui_items
 WHERE inventory_project=ANY($1) AND item_key=ANY($2) AND capture_script IS NOT NULL`, projects, checks)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var dep uiDependency
			var data []byte
			var script *pb.UiPageScript
			if err := rows.Scan(&dep.project, &dep.key, &data); err != nil {
				rows.Close()
				return nil, err
			}
			if json.Unmarshal(data, &script) == nil {
				saved[dep] = script
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return chooseUIList(candidates, masters, saved, func(project string) int64 {
		if turn := turns[project]; turn != nil {
			return turn.taken
		}
		return 0
	}), nil
}

// chooseUIList gives the projects turns one after another, so that a large import never holds up a
// small one. A project whose lists all wait gives its turn to the next. The queue names the project
// with the oldest turn first. Taken counts the turns of a project.
func chooseUIList(queue []*uiCandidate, masters map[uiDependency]uiMaster, saved map[uiDependency]*pb.UiPageScript, taken func(project string) int64) *uiList {
	var order []string
	projects := map[string][]*uiCandidate{}
	for _, l := range queue {
		if l.ready && (l.staged > 0 || l.done() == len(l.input.States)) {
			return &l.uiList
		}
		if projects[l.project] == nil {
			order = append(order, l.project)
		}
		projects[l.project] = append(projects[l.project], l)
	}
	for _, project := range order {
		if next := chooseProjectList(projects[project], masters, saved, taken(project)); next != nil {
			return next
		}
	}
	return nil
}

func chooseProjectList(queue []*uiCandidate, masters map[uiDependency]uiMaster, saved map[uiDependency]*pb.UiPageScript, turn int64) *uiList {
	script := func(project string, state agentactions.UIState) *pb.UiPageScript {
		if state.Script != nil {
			return state.Script
		}
		return saved[uiDependency{project, state.Key}]
	}
	// Count teams, not repeated placements of the same sidebar.
	producers := map[uiDependency][]*uiCandidate{}
	waiters := map[uiDependency]map[string]bool{}
	for _, l := range queue {
		for _, state := range l.input.States[l.done():] {
			ref := uiDependency{l.project, state.Key}
			if owner, ok := masters[ref]; ok {
				if !(l.held && owner.passed) && (l.role == "lead" || l.role == "team_lead" && l.team == owner.team) {
					producers[ref] = append(producers[ref], l)
				}
			}
			for _, instance := range script(l.project, state).GetInstances() {
				dep := uiDependency{l.project, instance.GetKey()}
				if waiters[dep] == nil {
					waiters[dep] = map[string]bool{}
				}
				waiters[dep][l.team] = true
			}
		}
	}
	// Add a wait edge only when it leaves a path to a runnable producer.
	// An older, partially consumed list cannot move its own masters ahead
	// of a page. Two such lists can also be waiting on one another.
	waits := map[*uiCandidate][]*uiCandidate{}
	var reaches func(*uiCandidate, *uiCandidate, map[*uiCandidate]bool) bool
	reaches = func(from, to *uiCandidate, seen map[*uiCandidate]bool) bool {
		if from == to {
			return true
		}
		if seen[from] {
			return false
		}
		seen[from] = true
		for _, dep := range waits[from] {
			if reaches(dep, to, seen) {
				return true
			}
		}
		return false
	}
	var next *uiList
	best := -1
	for _, candidate := range queue {
		if !candidate.ready {
			continue
		}
		l := &candidate.uiList
		needed := func(key string) int {
			ref := uiDependency{l.project, key}
			if len(producers[ref]) == 0 {
				return 0
			}
			return len(waiters[ref])
		}
		// Only untouched lists can be reordered. Freeze this permutation at
		// first claim so every recovered cursor and child receipt stays valid.
		if !candidate.touched && !l.progress.Started && !l.progress.Planned && l.done() == 0 {
			order := make([]int, len(l.input.States))
			for i := range order {
				order[i] = i
			}
			slices.SortStableFunc(order, func(a, b int) int { return needed(l.input.States[b].Key) - needed(l.input.States[a].Key) })
			// A producer can also consume another result in the same list.
			// Preserve queue priority among independent states. Resolve local
			// prerequisites before the first claim freezes the permutation.
			byKey := map[string]int{}
			for i, state := range l.input.States {
				if _, ok := masters[uiDependency{l.project, state.Key}]; ok {
					byKey[state.Key] = i
				}
			}
			sorted := make([]int, 0, len(order))
			seen := make([]bool, len(order))
			var add func(int)
			add = func(i int) {
				if seen[i] {
					return
				}
				seen[i] = true
				for _, ref := range script(l.project, l.input.States[i]).GetInstances() {
					if j, ok := byKey[ref.GetKey()]; ok {
						add(j)
					}
				}
				sorted = append(sorted, i)
			}
			for _, i := range order {
				add(i)
			}
			order = sorted
			if !slices.IsSorted(order) {
				l.progress.Order = order
				l.applyOrder()
			}
		}
		priority := 0
		for i, state := range l.input.States[l.done():] {
			ref := uiDependency{l.project, state.Key}
			if _, master := masters[ref]; master {
				if count := needed(state.Key); count > 0 {
					priority = max(priority, 1+count)
				}
			}
			placements := slices.Clone(script(l.project, state).GetInstances())
			for _, key := range l.progress.Requires[state.Key] {
				placements = append(placements, &pb.UiInstance{Key: key})
			}
			// A later state in a mixed group must wait, even if the first
			// page is independent. Never commit a refusal just for waiting.
			blocked := slices.ContainsFunc(placements, func(in *pb.UiInstance) bool {
				for _, producer := range producers[uiDependency{l.project, in.GetKey()}] {
					if i > 0 {
						return true
					}
					if !reaches(producer, candidate, map[*uiCandidate]bool{}) {
						waits[candidate] = append(waits[candidate], producer)
						return true
					}
				}
				return false
			})
			if blocked {
				if i == 0 {
					priority = -1
				} else {
					l.boundary = i
				}
				break
			}
			if i == 0 && len(placements) > 0 {
				priority = 1
			}
		}
		if priority < 0 {
			continue
		}
		// A regular round-robin turn every fourth group bounds the wait of
		// teams that never produce a shared component.
		if turn%4 == 3 {
			return l
		}
		if priority > best {
			best = priority
			next = l
		}
	}
	return next
}

// Reserving the first turn and cancelling the list compete for the same
// row. A cancelled list never enters the browser, even after a restart.
func (s *Service) claimUIList(ctx context.Context, l *uiList) (bool, error) {
	if l.progress.Started {
		return true, nil
	}
	l.progress.Started = true
	progress, err := json.Marshal(l.progress)
	if err != nil {
		return false, err
	}
	var claimed bool
	err = s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE ui_lists SET progress=$2 WHERE id=$1 AND status='queued' AND call_id=$3 AND start_id=$4 AND progress=$5`, l.id, progress, l.call, l.start, l.original)
		claimed = tag.RowsAffected() == 1
		return err
	})
	return claimed, err
}
