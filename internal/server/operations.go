package server

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/xixihhhh/muxgate/internal/store"
)

func (s *Server) admin(r *http.Request) bool {
	return s.engine.Config().Server.IsAdmin(extractBearerToken(r))
}

func (s *Server) setFrozen(frozen bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.admin(r) {
			writeError(w, http.StatusForbidden, "admin_required", "Configure and use an administrator key.")
			return
		}
		if err := s.engine.Store().SetFrozen(frozen); err != nil {
			writeError(w, http.StatusInternalServerError, "state_write_failed", "Could not save the submission setting.")
			return
		}
		result := map[string]bool{"frozen": frozen}
		s.engine.Events().Publish("gateway.freeze", "", result)
		writeJSON(w, http.StatusOK, result)
	}
}

func frozenError(w http.ResponseWriter) {
	writeError(w, http.StatusServiceUnavailable, "service_frozen", store.ErrFrozen.Error())
}

func (s *Server) generation(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.engine.Store().Frozen() {
			frozenError(w)
			return
		}
		next(w, r)
	}
}

func (s *Server) ledgerFilter(r *http.Request) (store.LedgerFilter, error) {
	q := r.URL.Query()
	f := store.LedgerFilter{Project: projectFilter(r), Model: strings.TrimSpace(q.Get("model"))}
	for _, key := range []string{"project", "project_id", "model", "date", "from", "to", "format"} {
		if len(q[key]) > 1 {
			return f, errors.New("provide each filter once")
		}
	}
	for _, selector := range []string{q.Get("project_id"), q.Get("project"), r.Header.Get("X-MuxGate-Project")} {
		if val := strings.TrimSpace(selector); val != "" {
			if f.Project != "" && val != f.Project {
				return f, errors.New("choose one project")
			}
			f.Project = val
		}
	}
	if m, ok := s.engine.Catalog().Resolve(f.Model); ok {
		f.Model = m.ID
	}
	first, last := q.Get("from"), q.Get("to")
	if day := q.Get("date"); day != "" {
		if first != "" || last != "" {
			return f, errors.New("use either date or a from/to range")
		}
		first, last = day, day
	}
	var err error
	if first != "" {
		if f.Start, err = time.Parse(time.DateOnly, first); err != nil {
			return f, errors.New("use YYYY-MM-DD for UTC dates")
		}
	}
	if last != "" {
		if f.End, err = time.Parse(time.DateOnly, last); err != nil {
			return f, errors.New("use YYYY-MM-DD for UTC dates")
		}
		f.End = f.End.AddDate(0, 0, 1)
	}
	if !f.End.IsZero() && !f.Start.Before(f.End) {
		return f, errors.New("from must be on or before to")
	}
	return f, nil
}

// CSV is a spreadsheet download. Prevent text identifiers from becoming formulas.
func cell(s string) string {
	v := strings.TrimSpace(s)
	if v != "" && strings.ContainsRune("=+-@＝＋－＠", []rune(v)[0]) || strings.HasPrefix(s, "\t") || strings.HasPrefix(s, "\r") || strings.HasPrefix(s, "\n") {
		return "'" + s
	}
	return s
}

func (s *Server) handleLedger(w http.ResponseWriter, r *http.Request) {
	scoped, _ := r.Context().Value(ctxProjectKey).(string)
	if !s.admin(r) && scoped == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Sign in to export a ledger.")
		return
	}
	if p := r.URL.Query().Get("project_id"); scoped != "" && p != "" && p != scoped {
		writeError(w, 403, "project_key_mismatch", "Choose your own project.")
		return
	}
	f, err := s.ledgerFilter(r)
	if err != nil {
		writeError(w, 400, "invalid_filter", err.Error())
		return
	}
	format := strings.ToLower(r.URL.Query().Get("format"))
	if format == "" {
		format = "json"
	}
	if format != "csv" && format != "json" {
		writeError(w, 400, "invalid_format", "Choose csv or json.")
		return
	}
	rows := s.engine.Store().Ledger(f)
	w.Header().Set("Content-Disposition", `attachment; filename="muxgate-ledger.`+format+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if format == "json" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": rows, "total": len(rows), "currency": "USD", "timezone": "UTC"})
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	out := csv.NewWriter(w)
	out.UseCRLF = true
	defer out.Flush()
	if out.Write([]string{"timestamp", "project_id", "job_id", "provider", "model", "cost_usd", "saved_usd", "cache_hit", "vcr_replay", "dry_run"}) != nil {
		return
	}
	for _, row := range rows {
		if err := out.Write([]string{
			row.Timestamp.UTC().Format(time.RFC3339Nano), cell(row.ProjectID), cell(row.JobID), cell(row.Provider), cell(row.Model),
			strconv.FormatFloat(row.CostUSD, 'f', 4, 64), strconv.FormatFloat(row.SavedUSD, 'f', 4, 64),
			strconv.FormatBool(row.CacheHit), strconv.FormatBool(row.VCRReplay), strconv.FormatBool(row.DryRun),
		}); err != nil {
			return
		}
	}
}
