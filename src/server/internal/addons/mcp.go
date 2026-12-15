package addons

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type object = map[string]any
type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// ServeHTTP is a stateless, request/response MCP endpoint. It does not use the
// website session, accept browser calls or provide a general database query.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if len(r.Header.Values("Origin")) > 0 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(r.Header.Values("Authorization")) != 1 || len(token) != len("lgtm_mcp_")+64 || !strings.HasPrefix(token, "lgtm_mcp_") {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<10))
	var msg rpcMessage
	if err != nil || json.Unmarshal(data, &msg) != nil || msg.JSONRPC != "2.0" || msg.Method == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	digest := hash([]byte(token))
	var who caller
	var result object
	err = s.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		d, err := read(ctx, tx)
		if err != nil {
			return err
		}
		if d.find("studio-mcp").GetInstalled().GetEffective() != "on" {
			return nil
		}
		for _, c := range d.Callers {
			if subtle.ConstantTimeCompare([]byte(c.Hash), []byte(digest)) == 1 {
				who = c
				result, err = who.respond(ctx, tx, msg)
				return err
			}
		}
		return nil
	})
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if who.ID == "" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if time.Since(who.LastUsed) > time.Minute {
		_ = s.change(ctx, func(d *state) error {
			for i, c := range d.Callers {
				if c.ID == who.ID {
					d.Callers[i].LastUsed = time.Now().UTC()
				}
			}
			return nil
		})
	}
	if msg.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	result["id"] = msg.ID
	result["jsonrpc"] = "2.0"
	_ = json.NewEncoder(w).Encode(result)
}

func (c caller) respond(ctx context.Context, tx *store.ReadTx, msg rpcMessage) (object, error) {
	success := func(value object) (object, error) { return object{"result": value}, nil }
	invalid := func() (object, error) {
		return object{"error": object{"code": -32602, "message": "Unknown tool or invalid arguments."}}, nil
	}
	switch msg.Method {
	case "initialize":
		var version struct{ ProtocolVersion string }
		_ = json.Unmarshal(msg.Params, &version)
		switch version.ProtocolVersion {
		case "2025-03-26", "2025-06-18":
		default:
			version.ProtocolVersion = "2025-11-25"
		}
		return success(object{"protocolVersion": version.ProtocolVersion, "serverInfo": object{"name": "lgtm-studio", "version": "1.0.0"}, "capabilities": object{"tools": object{}}})
	case "ping":
		return success(object{})
	case "tools/list":
		available := []object{}
		for _, t := range tools {
			if !slices.Contains(c.Permissions, t.permission) {
				continue
			}
			props := object{}
			if t.name == "list_agents" {
				props["project"] = object{"type": "string"}
			}
			available = append(available, object{"name": t.name, "description": t.description, "inputSchema": object{"type": "object", "properties": props, "additionalProperties": false}})
		}
		return success(object{"tools": available})
	case "tools/call":
		if msg.ID == nil {
			return invalid()
		}
		var params struct {
			Name      string
			Arguments map[string]string
		}
		if json.Unmarshal(msg.Params, &params) != nil {
			return invalid()
		}
		project := params.Arguments["project"]
		if len(params.Arguments) > 0 && (params.Name != "list_agents" || len(params.Arguments) > 1 || project == "") {
			return invalid()
		}
		for _, t := range tools {
			if t.name != params.Name || !slices.Contains(c.Permissions, t.permission) {
				continue
			}
			rows, err := c.list(ctx, tx, t.name, project)
			if err != nil {
				return nil, err
			}
			data, err := json.Marshal(rows)
			if err != nil {
				return nil, err
			}
			return success(object{"content": []object{{"type": "text", "text": string(data)}}})
		}
		return invalid()
	default:
		return object{"error": object{"code": -32601, "message": "Unknown method."}}, nil
	}
}

// Both tools omit goals, transcripts, credentials, file paths and process data.
func (c caller) list(ctx context.Context, tx *store.ReadTx, tool, filter string) ([]object, error) {
	query := "SELECT id,name FROM projects ORDER BY id"
	if tool == "list_agents" {
		query = "SELECT id,name,project_id,state FROM agents ORDER BY id"
	}
	rows, err := tx.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := []object{}
	for rows.Next() {
		var id, name, project, state string
		if tool == "list_agents" {
			err = rows.Scan(&id, &name, &project, &state)
		} else {
			err = rows.Scan(&id, &name)
			project = id
		}
		if err != nil {
			return nil, err
		}
		if filter != "" && project != filter || len(c.Projects) > 0 && !slices.Contains(c.Projects, project) {
			continue
		}
		item := object{"id": id, "name": name}
		if tool == "list_agents" {
			item["project"] = project
			item["state"] = state
		}
		records = append(records, item)
		if len(records) >= 200 {
			break
		}
	}
	return records, rows.Err()
}
