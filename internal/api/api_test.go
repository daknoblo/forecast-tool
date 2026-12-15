package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daknoblo/forecast-tool/internal/forecast"
	"github.com/daknoblo/forecast-tool/internal/models"
	"github.com/daknoblo/forecast-tool/internal/storage"
)

const (
	readTok  = "read-secret-token"
	writeTok = "write-secret-token"
)

func TestProjectWritesIgnoreUnchangedLegacyErrors(t *testing.T) {
	st := newTestStore(t)
	year := activeYear(t, st)
	seedProject(t, st, models.Project{ID: "bad", AssignmentID: "old", Name: "Legacy", FiscalYear: year, StartDate: "2026-04-27", EndDate: "2025-06-28"})
	h := newTestServer(t, st, readTok, writeTok)
	rec := do(t, h, "POST", "/api/v1/projects", writeTok, map[string]any{"name": "New", "assignmentId": "new", "budgetHours": 200})
	if rec.Code != http.StatusCreated {
		t.Fatal(rec.Code, rec.Body.String())
	}
	var created models.Project
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id     string
		body   map[string]any
		status int
	}{
		{created.ID, map[string]any{"budgetHours": 168}, http.StatusOK},
		{created.ID, map[string]any{"startDate": "2027-01-02", "endDate": "2026-12-01"}, http.StatusBadRequest},
		{"bad", map[string]any{"name": "Still invalid"}, http.StatusBadRequest},
		{"bad", map[string]any{"endDate": "2026-12-31"}, http.StatusOK},
	} {
		rec := do(t, h, "PUT", "/api/v1/projects/"+tc.id, writeTok, tc.body)
		if rec.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.id, rec.Code, rec.Body.String())
		}
	}
	if err := models.Validate(st.Snapshot()); err != nil {
		t.Fatalf("repair failed: %v", err)
	}
}

func newTestStore(t *testing.T) *storage.Store {
	t.Helper()
	st, err := storage.New(filepath.Join(t.TempDir(), "data.json"))
	if err != nil {
		t.Fatalf("storage.New: %v", err)
	}
	return st
}

func newTestServer(t *testing.T, st *storage.Store, read, write string) http.Handler {
	t.Helper()
	t.Setenv(ReadTokenEnv, read)
	t.Setenv(WriteTokenEnv, write)
	return New(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func do(t *testing.T, h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, r)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func activeYear(t *testing.T, st *storage.Store) int {
	t.Helper()
	return st.Snapshot().Settings.Year
}

// setFYAroundToday shifts the fiscal year so today sits roughly in its middle.
// Hours are attributed to the fiscal year of their DATE, so a fixture seeding
// days around today must make sure they all fall into the reviewed year.
func setFYAroundToday(t *testing.T, st *storage.Store) int {
	t.Helper()
	now := time.Now().UTC()
	startMonth := int(now.AddDate(0, -5, 0).Month())
	year := forecast.FiscalYearOf(now, startMonth)
	if err := st.Update(func(d *models.Data) error {
		d.Settings.FiscalYearStartMonth = startMonth
		d.Settings.Year = year
		return nil
	}); err != nil {
		t.Fatalf("set fiscal year: %v", err)
	}
	return year
}

func seedProject(t *testing.T, st *storage.Store, p models.Project) {
	t.Helper()
	if err := st.Update(func(d *models.Data) error {
		d.Projects = append(d.Projects, p)
		return nil
	}); err != nil {
		t.Fatalf("seed project: %v", err)
	}
}

func TestAuthMatrix(t *testing.T) {
	st := newTestStore(t)
	h := newTestServer(t, st, readTok, writeTok)

	cases := []struct {
		name   string
		method string
		path   string
		token  string
		body   any
		want   int
	}{
		{"no token", http.MethodGet, "/api/v1/data", "", nil, http.StatusUnauthorized},
		{"bad token", http.MethodGet, "/api/v1/data", "nope", nil, http.StatusUnauthorized},
		{"read GET", http.MethodGet, "/api/v1/data", readTok, nil, http.StatusOK},
		{"write GET", http.MethodGet, "/api/v1/data", writeTok, nil, http.StatusOK},
		{"read cannot write", http.MethodPost, "/api/v1/projects", readTok, map[string]any{"name": "X"}, http.StatusForbidden},
		{"write can write", http.MethodPost, "/api/v1/projects", writeTok, map[string]any{"name": "X", "assignmentId": "5641245"}, http.StatusCreated},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rr := do(t, h, c.method, c.path, c.token, c.body)
			if rr.Code != c.want {
				t.Fatalf("got %d, want %d (body: %s)", rr.Code, c.want, rr.Body.String())
			}
		})
	}
}

func TestAPIDisabledWhenNoTokens(t *testing.T) {
	st := newTestStore(t)
	h := newTestServer(t, st, "", "")
	rr := do(t, h, http.MethodGet, "/api/v1/data", readTok, nil)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503 (body: %s)", rr.Code, rr.Body.String())
	}
}

func TestReadTokenGrantsOnlyRead(t *testing.T) {
	st := newTestStore(t)
	// Only a write token configured: a read-only client has no valid token.
	h := newTestServer(t, st, "", writeTok)
	if rr := do(t, h, http.MethodGet, "/api/v1/data", readTok, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("stale read token should be 401, got %d", rr.Code)
	}
	if rr := do(t, h, http.MethodGet, "/api/v1/data", writeTok, nil); rr.Code != http.StatusOK {
		t.Fatalf("write token GET should be 200, got %d", rr.Code)
	}
}

func TestSyncEntries(t *testing.T) {
	st := newTestStore(t)
	year := activeYear(t, st)
	seedProject(t, st, models.Project{ID: "p1", Name: "Projekt 1", BudgetHours: 100, Color: "#3cb44b", Active: true, FiscalYear: year})
	seedProject(t, st, models.Project{ID: "pw", Name: "Fenster", BudgetHours: 40, Color: "#4363d8", Active: true, FiscalYear: year, StartDate: fmt.Sprintf("%04d-07-01", year), EndDate: fmt.Sprintf("%04d-07-31", year)})
	h := newTestServer(t, st, readTok, writeTok)

	day1 := fmt.Sprintf("%04d-07-01", year)
	day2 := fmt.Sprintf("%04d-07-02", year)
	outside := fmt.Sprintf("%04d-09-01", year)
	body := map[string]any{"entries": []map[string]any{
		{"date": day1, "projectId": "p1", "hours": 6},
		{"date": day2, "projectId": "p1", "hours": 4},
		// unknown project -> skipped
		{"date": day1, "projectId": "ghost", "hours": 3},
		// outside the booking window -> still written
		{"date": outside, "projectId": "pw", "hours": 2},
	}}
	rr := do(t, h, http.MethodPost, "/api/v1/entries/sync", writeTok, body)
	if rr.Code != http.StatusOK {
		t.Fatalf("sync got %d (body: %s)", rr.Code, rr.Body.String())
	}
	var res syncResult
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode sync result: %v", err)
	}
	if res.Upserted != 3 || res.Deleted != 0 || len(res.Skipped) != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}

	// The out-of-window entry is editable and deletable like any other.
	rr = do(t, h, http.MethodGet, "/api/v1/entries?projectId=pw", readTok, nil)
	var outListed struct {
		Entries []models.Entry `json:"entries"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &outListed); err != nil {
		t.Fatalf("decode out-of-window entries: %v", err)
	}
	if len(outListed.Entries) != 1 || outListed.Entries[0].Hours != 2 {
		t.Fatalf("out-of-window entry not persisted: %+v", outListed.Entries)
	}
	edit := map[string]any{"entries": []map[string]any{{"date": outside, "projectId": "pw", "hours": 5}}}
	if err := json.Unmarshal(do(t, h, http.MethodPost, "/api/v1/entries/sync", writeTok, edit).Body.Bytes(), &res); err != nil {
		t.Fatalf("decode edit result: %v", err)
	}
	if res.Upserted != 1 || len(res.Skipped) != 0 {
		t.Fatalf("editing an out-of-window entry must work: %+v", res)
	}
	dropOutside := map[string]any{"entries": []map[string]any{{"date": outside, "projectId": "pw", "hours": 0}}}
	if err := json.Unmarshal(do(t, h, http.MethodPost, "/api/v1/entries/sync", writeTok, dropOutside).Body.Bytes(), &res); err != nil {
		t.Fatalf("decode out-of-window delete: %v", err)
	}
	if res.Deleted != 1 || len(res.Skipped) != 0 {
		t.Fatalf("deleting an out-of-window entry must work: %+v", res)
	}

	// Verify persisted entries via the list endpoint.
	rr = do(t, h, http.MethodGet, "/api/v1/entries?projectId=p1", readTok, nil)
	var listed struct {
		Entries []models.Entry `json:"entries"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode entries: %v", err)
	}
	if len(listed.Entries) != 2 {
		t.Fatalf("want 2 persisted entries, got %d", len(listed.Entries))
	}

	// hours=0 deletes the entry for that (date, project).
	del := map[string]any{"entries": []map[string]any{{"date": day1, "projectId": "p1", "hours": 0}}}
	rr = do(t, h, http.MethodPost, "/api/v1/entries/sync", writeTok, del)
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode delete result: %v", err)
	}
	if res.Deleted != 1 || res.Upserted != 0 {
		t.Fatalf("delete result unexpected: %+v", res)
	}
	rr = do(t, h, http.MethodGet, "/api/v1/entries?projectId=p1", readTok, nil)
	_ = json.Unmarshal(rr.Body.Bytes(), &listed)
	if len(listed.Entries) != 1 {
		t.Fatalf("one entry should remain after delete, got %d", len(listed.Entries))
	}
}

func TestProjectsCRUD(t *testing.T) {
	st := newTestStore(t)
	h := newTestServer(t, st, readTok, writeTok)

	// Create.
	rr := do(t, h, http.MethodPost, "/api/v1/projects", writeTok, map[string]any{"name": "Neu", "assignmentId": "5641245", "budgetHours": 80})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create got %d (body: %s)", rr.Code, rr.Body.String())
	}
	var created models.Project
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	if created.ID == "" || created.Name != "Neu" || created.BudgetHours != 80 || created.AssignmentID != "5641245" {
		t.Fatalf("unexpected created project: %+v", created)
	}

	// Update.
	rr = do(t, h, http.MethodPut, "/api/v1/projects/"+created.ID, writeTok, map[string]any{"budgetHours": 120, "active": false})
	if rr.Code != http.StatusOK {
		t.Fatalf("update got %d (body: %s)", rr.Code, rr.Body.String())
	}
	rr = do(t, h, http.MethodGet, "/api/v1/projects/"+created.ID, readTok, nil)
	var got models.Project
	_ = json.Unmarshal(rr.Body.Bytes(), &got)
	if got.BudgetHours != 120 || got.Active {
		t.Fatalf("update not reflected: %+v", got)
	}

	// Delete.
	if rr := do(t, h, http.MethodDelete, "/api/v1/projects/"+created.ID, writeTok, nil); rr.Code != http.StatusOK {
		t.Fatalf("delete got %d", rr.Code)
	}
	if rr := do(t, h, http.MethodGet, "/api/v1/projects/"+created.ID, readTok, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("deleted project should be 404, got %d", rr.Code)
	}

	// AssignmentID is required on create.
	if rr := do(t, h, http.MethodPost, "/api/v1/projects", writeTok, map[string]any{"name": "Ohne Assignment", "budgetHours": 10}); rr.Code != http.StatusBadRequest {
		t.Fatalf("create without assignmentId should be 400, got %d", rr.Code)
	}
}

func TestVacationProjectEditableButNotDeletable(t *testing.T) {
	st := newTestStore(t)
	year := activeYear(t, st)
	h := newTestServer(t, st, readTok, writeTok)
	vacID := models.VacationProjectID(year)

	budgetBefore := projectByID(t, st, vacID).BudgetHours
	body := map[string]any{"name": "Urlaub & Frei", "budgetHours": 999}
	if rr := do(t, h, http.MethodPut, "/api/v1/projects/"+vacID, writeTok, body); rr.Code != http.StatusOK {
		t.Fatalf("vacation update should be 200, got %d (body: %s)", rr.Code, rr.Body.String())
	}
	vac := projectByID(t, st, vacID)
	if vac.Name != "Urlaub & Frei" {
		t.Errorf("name = %q, want %q", vac.Name, "Urlaub & Frei")
	}
	if vac.BudgetHours != budgetBefore {
		t.Errorf("budget = %v, want %v (derived from the FY settings)", vac.BudgetHours, budgetBefore)
	}
	if rr := do(t, h, http.MethodDelete, "/api/v1/projects/"+vacID, writeTok, nil); rr.Code != http.StatusConflict {
		t.Fatalf("vacation delete should be 409, got %d", rr.Code)
	}
}

// projectByID returns the stored project with the given id, failing the test
// when it is missing.
func projectByID(t *testing.T, st *storage.Store, id string) models.Project {
	t.Helper()
	for _, p := range st.Snapshot().Projects {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("project %q not found", id)
	return models.Project{}
}

func TestSettingsAndFY(t *testing.T) {
	st := newTestStore(t)
	year := activeYear(t, st)
	h := newTestServer(t, st, readTok, writeTok)

	// Global settings update.
	if rr := do(t, h, http.MethodPut, "/api/v1/settings", writeTok, map[string]any{"federalState": "BY", "weeklyTargetHours": 42}); rr.Code != http.StatusOK {
		t.Fatalf("settings update got %d (body: %s)", rr.Code, rr.Body.String())
	}
	if got := st.Snapshot().Settings; got.FederalState != "BY" || got.WeeklyTargetHours != 42 {
		t.Fatalf("settings not applied: %+v", got)
	}
	// Invalid federal state rejected.
	if rr := do(t, h, http.MethodPut, "/api/v1/settings", writeTok, map[string]any{"federalState": "XX"}); rr.Code != http.StatusBadRequest {
		t.Fatalf("invalid state should be 400, got %d", rr.Code)
	}

	// Per-FY settings drive the vacation project budget: 15*8 = 120h.
	path := fmt.Sprintf("/api/v1/settings/fiscal-years/%d", year)
	if rr := do(t, h, http.MethodPut, path, writeTok, map[string]any{"vacationDays": 15}); rr.Code != http.StatusOK {
		t.Fatalf("fy settings got %d (body: %s)", rr.Code, rr.Body.String())
	}
	rr := do(t, h, http.MethodGet, "/api/v1/projects/"+models.VacationProjectID(year), readTok, nil)
	var vac models.Project
	_ = json.Unmarshal(rr.Body.Bytes(), &vac)
	if vac.BudgetHours != 120 {
		t.Fatalf("vacation budget should be 120, got %v", vac.BudgetHours)
	}
	// The deprecated half-year keys are still accepted and summed.
	if rr := do(t, h, http.MethodPut, path, writeTok, map[string]any{"vacationDaysH1": 10, "vacationDaysH2": 5}); rr.Code != http.StatusOK {
		t.Fatalf("legacy fy settings got %d (body: %s)", rr.Code, rr.Body.String())
	}
	if got := st.Snapshot().FYFor(year).VacationDays; got != 15 {
		t.Fatalf("legacy half-year keys should sum to 15, got %d", got)
	}
}

func TestDashboardRangeSettings(t *testing.T) {
	st := newTestStore(t)
	h := newTestServer(t, st, readTok, writeTok)
	for _, choice := range models.DashboardRanges {
		rr := do(t, h, http.MethodPut, "/api/v1/settings", writeTok, map[string]any{"dashboardRange": choice.Key})
		if rr.Code != http.StatusOK {
			t.Fatalf("range %q: %d: %s", choice.Key, rr.Code, rr.Body.String())
		}
		var response struct {
			Settings models.Settings `json:"settings"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response.Settings.DashboardRange != choice.Key {
			t.Fatalf("response range = %q, want %q", response.Settings.DashboardRange, choice.Key)
		}
	}
	for _, invalid := range []string{"", "unknown"} {
		rr := do(t, h, http.MethodPut, "/api/v1/settings", writeTok, map[string]any{"dashboardRange": invalid})
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("invalid range %q: %d", invalid, rr.Code)
		}
	}
	if rr := do(t, h, http.MethodPut, "/api/v1/settings", writeTok, map[string]any{"weeklyTargetHours": 42}); rr.Code != http.StatusOK {
		t.Fatalf("partial update: %d", rr.Code)
	}
	if got := st.Snapshot().Settings.DashboardRange; got != "fy" {
		t.Fatalf("partial/invalid update changed range to %q", got)
	}
}

func TestMonthPlanningPromptSettings(t *testing.T) {
	st := newTestStore(t)
	h := newTestServer(t, st, readTok, writeTok)
	for _, prompt := range []string{"Prefer four booking days.", ""} {
		response := do(t, h, http.MethodPut, "/api/v1/settings", writeTok, map[string]any{"monthPlanningPrompt": prompt})
		if response.Code != http.StatusOK || st.Snapshot().Settings.MonthPlanningPrompt != prompt {
			t.Fatalf("prompt update: %d %s", response.Code, response.Body.String())
		}
	}
	response := do(t, h, http.MethodPut, "/api/v1/settings", writeTok, map[string]any{"monthPlanningPrompt": strings.Repeat("x", models.MaxMonthPlanningPrompt+1)})
	if response.Code != http.StatusBadRequest || st.Snapshot().Settings.MonthPlanningPrompt != "" {
		t.Fatal("oversized prompt changed settings")
	}
}

func TestMonthPlanningSystemPromptSettings(t *testing.T) {
	st := newTestStore(t)
	h := newTestServer(t, st, readTok, writeTok)
	for _, prompt := range []string{"Return only JSON.", ""} {
		response := do(t, h, http.MethodPut, "/api/v1/settings", writeTok, map[string]any{"monthPlanningSystemPrompt": prompt})
		if response.Code != http.StatusOK || st.Snapshot().Settings.MonthPlanningSystemPrompt != prompt {
			t.Fatalf("system prompt update: %d %s", response.Code, response.Body.String())
		}
	}
	response := do(t, h, http.MethodPut, "/api/v1/settings", writeTok, map[string]any{
		"monthPlanningPrompt":       "Must not be saved",
		"monthPlanningSystemPrompt": strings.Repeat("ä", models.MaxMonthPlanningPrompt+1),
	})
	if response.Code != http.StatusBadRequest || st.Snapshot().Settings.MonthPlanningPrompt != "" ||
		st.Snapshot().Settings.MonthPlanningSystemPrompt != "" {
		t.Fatal("invalid system prompt changed settings")
	}
}

func TestProjectsSummary(t *testing.T) {
	st := newTestStore(t)
	year := setFYAroundToday(t, st)
	seedProject(t, st, models.Project{ID: "p1", Name: "Projekt 1", BudgetHours: 100, Color: "#3cb44b", Active: true, FiscalYear: year})
	dayPast := time.Now().UTC().AddDate(0, 0, -30).Format("2006-01-02")
	dayFuture := time.Now().UTC().AddDate(0, 0, 30).Format("2006-01-02")
	if err := st.Update(func(d *models.Data) error {
		// Past day -> booked (actual); future day -> forecast.
		d.Entries = append(d.Entries,
			models.Entry{Date: dayPast, ProjectID: "p1", Hours: 8},
			models.Entry{Date: dayFuture, ProjectID: "p1", Hours: 6},
		)
		return nil
	}); err != nil {
		t.Fatalf("seed entries: %v", err)
	}
	h := newTestServer(t, st, readTok, writeTok)

	rr := do(t, h, http.MethodGet, "/api/v1/projects/summary", readTok, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("summary got %d (body: %s)", rr.Code, rr.Body.String())
	}
	type row struct {
		ID             string  `json:"id"`
		BudgetHours    float64 `json:"budgetHours"`
		ForecastHours  float64 `json:"forecastHours"`
		ActualHours    float64 `json:"actualHours"`
		ConsumedHours  float64 `json:"consumedHours"`
		RemainingHours float64 `json:"remainingHours"`
		UtilizationPct float64 `json:"utilizationPct"`
	}
	var resp struct {
		FiscalYear int   `json:"fiscalYear"`
		Projects   []row `json:"projects"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if resp.FiscalYear != year {
		t.Fatalf("fiscalYear = %d, want %d", resp.FiscalYear, year)
	}
	var p1 *row
	for i := range resp.Projects {
		if resp.Projects[i].ID == "p1" {
			p1 = &resp.Projects[i]
		}
	}
	if p1 == nil {
		t.Fatalf("project p1 missing in summary: %s", rr.Body.String())
	}
	if p1.ActualHours != 8 || p1.ForecastHours != 6 || p1.ConsumedHours != 14 || p1.RemainingHours != 86 || p1.UtilizationPct != 14 {
		t.Fatalf("unexpected p1 summary: %+v", *p1)
	}
}

func TestGetDataRedactsAIKey(t *testing.T) {
	st := newTestStore(t)
	if err := st.Update(func(d *models.Data) error {
		d.Settings.AI.APIKey = "super-secret-key"
		return nil
	}); err != nil {
		t.Fatalf("seed ai key: %v", err)
	}
	h := newTestServer(t, st, readTok, writeTok)
	rr := do(t, h, http.MethodGet, "/api/v1/data", readTok, nil)
	if strings.Contains(rr.Body.String(), "super-secret-key") {
		t.Fatalf("GET /data leaked the AI key: %s", rr.Body.String())
	}
}
