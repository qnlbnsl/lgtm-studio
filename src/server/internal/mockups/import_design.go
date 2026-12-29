package mockups

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
)

// The page and its flow opener need the same paths. Keep derived content out
// of the agent's request and the portable index, which already carries the mocks.
func selectDesign(ctx context.Context, q querier, repo string) (designRevision, error) {
	rev, err := selectStoredDesign(ctx, q, repo)
	d := rev.record
	if err != nil || len(d.Flows) > 0 && len(d.Components) > 0 {
		return rev, err
	}

	// A direct import keeps its mockups under the registering project, even
	// after the project closes. Applying a setup saves both records at its head.
	var project string
	err = q.QueryRow(ctx, `SELECT i.project_id FROM import_design_checkouts i
JOIN projects p ON p.id=i.project_id WHERE p.repository_id=$1 AND i.revision=$2`, repo, rev.number).Scan(&project)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return rev, err
	}
	scope := target{projectID: project, repositoryID: repo}
	mock, err := selectMock(ctx, q, scope.key(), "", 0)
	if errors.Is(err, pgx.ErrNoRows) {
		return rev, nil
	}
	if err != nil {
		return rev, err
	}
	if project == "" && mock.record.Commit != d.Commit {
		return rev, nil
	}
	// A flow opens its page from the commit of the drawing.
	if len(d.Flows) == 0 && mock.record.Commit == d.Commit {
		for _, screen := range mock.record.Screens {
			if !slices.ContainsFunc(screen.States, func(state *link.MockStateRecord) bool { return state.Path == screen.Path }) {
				d.Flows = append(d.Flows, &link.DesignFlowRecord{Screen: screen.Name, Path: screen.Path})
			}
			for _, state := range screen.States {
				d.Flows = append(d.Flows, &link.DesignFlowRecord{Screen: screen.Name, State: state.Name, Path: state.Path})
			}
		}
	}
	if len(d.Components) == 0 {
		for _, c := range mock.record.Components {
			d.Components = append(d.Components, &link.DesignComponentRecord{Name: c.Name, DemoPath: c.DemoPath})
		}
	}
	// Screen names repeat once per state. Bound the expanded message, too.
	if proto.Size(d) > importlimits.IndexBytes {
		return rev, connect.NewError(connect.CodeResourceExhausted, errInvalid)
	}
	return rev, nil
}

func cssSource(source string) bool { return strings.HasSuffix(strings.ToLower(source), ".css") }

func needsDesignValues(file *web.DesignFile) bool {
	return len(file.Values) == 0 && slices.ContainsFunc(file.SourcePaths, cssSource)
}

// Read outside the database transaction. A CSS declaration describes the
// website value only. Keep the selector on overrides so themes stay distinct.
func (s *Service) designValues(ctx context.Context, p place, file *web.DesignFile) ([]*web.DesignValue, error) {
	var values []*web.DesignValue
	remaining := importlimits.IndexBytes - proto.Size(file)
	for _, source := range file.SourcePaths {
		if !cssSource(source) {
			continue
		}
		data, err := s.readCommitted(ctx, p, file.Commit, source)
		if err != nil {
			return nil, err
		}
		parser := css.NewParser(parse.NewInputBytes(data), false)
		var scopes []string
		for {
			grammar, _, data := parser.Next()
			if grammar == css.ErrorGrammar {
				if parser.Err() != io.EOF {
					return nil, errInvalid
				}
				break
			}
			switch grammar {
			case css.BeginRulesetGrammar, css.BeginAtRuleGrammar:
				var scope strings.Builder
				if grammar == css.BeginAtRuleGrammar {
					scope.Write(data)
				}
				for _, token := range parser.Values() {
					scope.Write(token.Data)
				}
				scopes = append(scopes, scope.String())
			case css.EndRulesetGrammar, css.EndAtRuleGrammar:
				scopes = scopes[:len(scopes)-1]
			case css.CustomPropertyGrammar:
				name := string(data)
				v := &web.DesignValue{Name: name, Group: propertyGroup(name), WebsiteValue: strings.TrimSpace(string(parser.Values()[0].Data))}
				if scope := strings.Join(scopes, " "); scope != "" && scope != ":root" {
					v.Name += " " + scope
				}
				remaining -= proto.Size(v) + 6 // Include the field tag and length prefix.
				if remaining < 0 {
					return nil, connect.NewError(connect.CodeResourceExhausted, errInvalid)
				}
				values = append(values, v)
			}
		}
	}
	return values, nil
}

func propertyGroup(name string) web.DesignGroup {
	prefix, _, _ := strings.Cut(strings.TrimPrefix(name, "--"), "-")
	switch prefix {
	case "font", "text", "weight", "measure", "leading", "lineHeight", "type":
		return web.DesignGroup_DESIGN_GROUP_TYPE
	case "space", "spacing", "gap", "inset", "row", "control", "topbar", "tabrow", "padding", "margin":
		return web.DesignGroup_DESIGN_GROUP_SPACE
	case "radius", "border", "shadow", "shape":
		return web.DesignGroup_DESIGN_GROUP_SHAPE
	case "motion", "ease", "duration", "transition", "animation":
		return web.DesignGroup_DESIGN_GROUP_MOTION
	case "icon", "icons":
		return web.DesignGroup_DESIGN_GROUP_ICONS
	default:
		return web.DesignGroup_DESIGN_GROUP_PALETTE
	}
}
