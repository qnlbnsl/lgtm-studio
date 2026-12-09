package realserver

import (
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// These controls observe the disposable database and stage a disposable checkout.
// All preferences, grants and launches still pass through the real public services.
func (s *stack) modelControls(t *testing.T, mux *http.ServeMux) {
	env := s.server.Environment()
	secret, err := os.ReadFile(env["LGTM_POSTGRES_PASSWORD_FILE"])
	if err != nil {
		t.Fatal("Could not read the disposable database credential.")
	}
	dsn := url.URL{Scheme: "postgresql", User: url.UserPassword(env["LGTM_POSTGRES_USER"], strings.TrimSpace(string(secret))),
		Host: net.JoinHostPort(env["LGTM_POSTGRES_HOST"], env["LGTM_POSTGRES_PORT"]), Path: "/" + env["LGTM_POSTGRES_DATABASE"], RawQuery: "sslmode=disable"}
	connectDB := func(w http.ResponseWriter, r *http.Request) *pgx.Conn {
		db, err := pgx.Connect(r.Context(), dsn.String())
		if err != nil {
			http.Error(w, "Could not read the disposable database.", http.StatusInternalServerError)
		}
		return db
	}
	mux.HandleFunc("GET /models-state", func(w http.ResponseWriter, r *http.Request) {
		db := connectDB(w, r)
		if db == nil {
			return
		}
		defer db.Close(r.Context())
		out := map[string]any{}
		for key, query := range map[string]string{
			"resolutions": "SELECT resolution FROM model_policy_resolutions ORDER BY recorded_at,id",
			"fallbacks":   "SELECT fallback FROM model_policy_attention_history ORDER BY sequence",
			"grants":      "SELECT grant_record FROM model_policy_grants ORDER BY id",
			"agents":      "SELECT model_selection FROM agents WHERE model_selection IS NOT NULL ORDER BY id",
			"settings":    "SELECT settings FROM service_settings WHERE id=1",
		} {
			rows, err := db.Query(r.Context(), query)
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			values := []json.RawMessage{}
			for rows.Next() {
				var data []byte
				if err = rows.Scan(&data); err != nil {
					break
				}
				var msg proto.Message = &v1.ModelResolution{}
				if key == "fallbacks" {
					msg = &v1.ModelScopeFallback{}
				}
				if key == "grants" {
					msg = &v1.ModelOverrideGrant{}
				}
				if key == "agents" {
					msg = &v1.AgentModelSelection{}
				}
				if key == "settings" {
					msg = &v1.ServiceSettings{}
				}
				if err = proto.Unmarshal(data, msg); err != nil {
					break
				}
				var encoded []byte
				encoded, err = protojson.Marshal(msg)
				if err != nil {
					break
				}
				values = append(values, encoded)
			}
			rows.Close()
			if err != nil || rows.Err() != nil {
				http.Error(w, "Could not decode model history.", 500)
				return
			}
			out[key] = values
		}
		var items int
		if err := db.QueryRow(r.Context(), "SELECT count(*) FROM model_policy_attention WHERE state='open'").Scan(&items); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		out["openItems"] = items
		var repository, folder string
		if err := db.QueryRow(r.Context(), "SELECT repository_id,id FROM repository_folders WHERE machine_id=$1 ORDER BY id LIMIT 1", s.machineID).Scan(&repository, &folder); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		out["repository"], out["folder"], out["machine"] = repository, folder, s.machineID
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	// Reconstruct the saved version stamps of a prior release. The running list
	// remains the real embedded release. No choice is changed by this fixture.
	mux.HandleFunc("POST /models-prior-release", func(w http.ResponseWriter, r *http.Request) {
		db := connectDB(w, r)
		if db == nil {
			return
		}
		defer db.Close(r.Context())
		tx, err := db.Begin(r.Context())
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		defer tx.Rollback(r.Context())
		var data []byte
		if err = tx.QueryRow(r.Context(), "SELECT settings FROM service_settings WHERE id=1 FOR UPDATE").Scan(&data); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		settings := &v1.ServiceSettings{}
		if err = proto.Unmarshal(data, settings); err != nil || settings.ModelDefaults == nil {
			http.Error(w, "No saved model defaults.", 500)
			return
		}
		settings.ModelDefaults.AcknowledgedListVersion = "browser-previous-release"
		for _, g := range settings.ModelDefaults.GroupSlots {
			g.Ladder.SourceListVersion = "browser-previous-release"
		}
		for _, work := range settings.ModelDefaults.WorkOverrides {
			work.Ladder.SourceListVersion = "browser-previous-release"
		}
		data, err = proto.Marshal(settings)
		if err == nil {
			_, err = tx.Exec(r.Context(), "UPDATE service_settings SET settings=$1,revision=revision+1 WHERE id=1", data)
		}
		if err == nil {
			err = tx.Commit(r.Context())
		}
		if err != nil {
			http.Error(w, "Could not seed the previous release.", 500)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /models-stage", func(w http.ResponseWriter, r *http.Request) {
		db := connectDB(w, r)
		if db == nil {
			return
		}
		defer db.Close(r.Context())
		var checkout string
		if err := db.QueryRow(r.Context(), "SELECT worktree_path FROM agents WHERE id=(SELECT lead_agent_id FROM projects WHERE id=$1)", r.URL.Query().Get("project")).Scan(&checkout); err != nil {
			http.Error(w, "No disposable checkout.", 404)
			return
		}
		if err := os.WriteFile(filepath.Join(checkout, "src", "tracked"), []byte("A staged Models browser change.\n"), 0o600); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		cmd := exec.CommandContext(r.Context(), "git", "add", "src/tracked")
		cmd.Dir = checkout
		if _, err := cmd.CombinedOutput(); err != nil {
			http.Error(w, "Could not stage the disposable change.", 500)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
