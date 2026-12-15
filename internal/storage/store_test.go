package storage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/daknoblo/forecast-tool/internal/models"
)

func TestMutateIsolatesUnchangedProjectErrors(t *testing.T) {
	s, path := newStore(t)
	bad := models.Project{ID: "bad", AssignmentID: "old", Name: "Legacy", FiscalYear: 2027, Active: true, StartDate: "2026-04-27", EndDate: "2025-06-28"}
	if err := s.Update(func(d *models.Data) error {
		d.Projects = append(d.Projects, bad)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	good := models.Project{ID: "good", AssignmentID: "new", Name: "New", FiscalYear: 2027, Active: true}
	if err := s.Mutate(func(d *models.Data) error {
		d.Projects = append(d.Projects, good)
		return nil
	}); err != nil {
		t.Fatalf("unrelated creation blocked: %v", err)
	}
	if err := models.Validate(s.Snapshot()); err == nil {
		t.Fatal("strict validation must still report the legacy error")
	}
	for _, tc := range []struct {
		name string
		edit func(*models.Data)
	}{
		{"change-invalid-project", func(d *models.Data) { d.Projects[len(d.Projects)-2].Name = "Changed" }},
		{"new-invalid-project", func(d *models.Data) {
			p := bad
			p.ID = "bad2"
			p.AssignmentID = "other"
			d.Projects = append(d.Projects, p)
		}},
		{"duplicate-id", func(d *models.Data) { d.Projects = append(d.Projects, good) }},
		{"duplicate-assignment", func(d *models.Data) { p := good; p.ID = "good2"; d.Projects = append(d.Projects, p) }},
		{"orphan-entry", func(d *models.Data) {
			d.Entries = append(d.Entries, models.Entry{Date: "2026-08-03", ProjectID: "missing", Hours: 8})
		}},
		{"invalid-settings", func(d *models.Data) { d.Settings.Language = "xx" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := s.Snapshot()
			if err := s.Mutate(func(d *models.Data) error { tc.edit(d); return nil }); err == nil {
				t.Fatal("invalid mutation accepted")
			}
			reopened, err := New(path)
			if err != nil || !reflect.DeepEqual(before, s.Snapshot()) || !reflect.DeepEqual(before, reopened.Snapshot()) {
				t.Fatal("rejected mutation changed memory or disk")
			}
		})
	}
	if err := s.Mutate(func(d *models.Data) error {
		d.Projects[len(d.Projects)-1].Name = "Updated"
		d.Entries = append(d.Entries, models.Entry{Date: "2026-08-03", ProjectID: "good", Hours: 8})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(path)
	if err != nil || !reflect.DeepEqual(s.Snapshot(), reopened.Snapshot()) {
		t.Fatal("valid changes failed to persist alongside legacy error")
	}
	before := s.Snapshot()
	if err := os.Mkdir(path+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.Mutate(func(d *models.Data) error { d.Projects[len(d.Projects)-1].Name = "Failed"; return nil }); err == nil || !reflect.DeepEqual(before, s.Snapshot()) {
		t.Fatal("disk failure must roll back even with legacy errors")
	}
}

func TestMonthPlanningPersistenceAndRollback(t *testing.T) {
	s, path := newStore(t)
	if err := s.Mutate(func(d *models.Data) error {
		d.Settings.MonthPlanningPrompt = "Prefer blocks on four days."
		d.Settings.MonthPlanningSystemPrompt = "Preserve weekly totals and return JSON."
		d.SavedMonthPlans = map[string]string{"2026-09": "2026-09-23T12:00:00Z"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(path)
	if err != nil || !reflect.DeepEqual(s.Snapshot(), reopened.Snapshot()) {
		t.Fatal("monthly settings did not survive reopening")
	}
	before := s.Snapshot()
	copy := s.Snapshot()
	copy.SavedMonthPlans["2026-09"] = "changed"
	if !reflect.DeepEqual(s.Snapshot(), before) {
		t.Fatal("snapshot aliases saved month markers")
	}
	if err := os.Mkdir(path+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.Mutate(func(d *models.Data) error {
		d.Settings.MonthPlanningPrompt = "must not survive failure"
		d.Settings.MonthPlanningSystemPrompt = "must not survive failure either"
		d.SavedMonthPlans["2026-10"] = "2026-09-23T13:00:00Z"
		return nil
	}); err == nil {
		t.Fatal("expected persistence failure")
	}
	if !reflect.DeepEqual(before, s.Snapshot()) {
		t.Fatal("failed write changed in-memory state")
	}
	reopened, err = New(path)
	if err != nil || !reflect.DeepEqual(before, reopened.Snapshot()) {
		t.Fatal("failed write changed persisted state")
	}
}

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data.json")
	s, err := New(path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s, path
}

// A fresh store must come up with a usable document: a fiscal year, the
// traffic-light defaults and the auto-managed vacation project.
func TestNewStoreIsSelfConsistent(t *testing.T) {
	s, path := newStore(t)
	d := s.Snapshot()

	if !models.ValidYear(d.Settings.Year) {
		t.Errorf("year = %d, want a plausible fiscal year", d.Settings.Year)
	}
	if d.Settings.WeeklyTargetHours <= 0 || d.Settings.FederalState == "" {
		t.Errorf("settings not defaulted: %+v", d.Settings)
	}
	if d.Settings.DashboardRange != models.DefaultDashboardRange {
		t.Errorf("dashboard range = %q, want %q", d.Settings.DashboardRange, models.DefaultDashboardRange)
	}
	if u := d.Settings.Utilization; u.MinHours == 0 && u.OptimalHours == 0 && u.OverHours == 0 {
		t.Error("utilization thresholds were left unset")
	}
	var vac int
	for _, p := range d.Projects {
		if p.IsVacation() && p.FiscalYear == d.Settings.Year {
			vac++
		}
	}
	if vac != 1 {
		t.Errorf("%d vacation projects for the active FY, want exactly 1", vac)
	}
	if err := models.Validate(d); err != nil {
		t.Errorf("a fresh document does not validate: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the store did not persist itself: %v", err)
	}
}

func TestLegacyDashboardRangeAndValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	if err := os.WriteFile(path, []byte(`{"settings":{"year":2027}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Snapshot().Settings.DashboardRange; got != models.DefaultDashboardRange {
		t.Fatalf("legacy default = %q", got)
	}
	for _, choice := range models.DashboardRanges {
		if err := s.Mutate(func(d *models.Data) error {
			d.Settings.DashboardRange = choice.Key
			return nil
		}); err != nil {
			t.Fatalf("valid range %q: %v", choice.Key, err)
		}
	}
	before := s.Snapshot().Settings.DashboardRange
	if err := s.Mutate(func(d *models.Data) error {
		d.Settings.DashboardRange = "invalid"
		return nil
	}); err == nil {
		t.Fatal("invalid dashboard range accepted")
	}
	if got := s.Snapshot().Settings.DashboardRange; got != before {
		t.Fatalf("rejected mutation changed range to %q", got)
	}
}

// Legacy documents carried separate forecast and actual entries. Loading one
// has to collapse them to a single value per day and project, with the booked
// actual winning over the forecast.
func TestLoadCollapsesLegacyEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	raw := models.Data{
		Settings: models.Settings{Year: 2027, FederalState: "BY", WeeklyTargetHours: 40, FiscalYearStartMonth: 7},
		Projects: []models.Project{
			{ID: "p1", AssignmentID: "1", Name: "Alpha", BudgetHours: 100, Active: true, FiscalYear: 2027},
		},
		Entries: []models.Entry{
			{Date: "2026-09-01", ProjectID: "p1", Hours: 6, Kind: models.KindForecast},
			{Date: "2026-09-01", ProjectID: "p1", Hours: 8, Kind: models.KindActual},
			{Date: "2026-09-02", ProjectID: "p1", Hours: 2, Kind: models.KindForecast},
			{Date: "2026-09-02", ProjectID: "p1", Hours: 3, Kind: models.KindForecast},
			{Date: "2026-09-03", ProjectID: "p1", Hours: 0, Kind: models.KindForecast},
		},
	}
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	s, err := New(path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	got := map[string]float64{}
	for _, e := range s.Snapshot().Entries {
		if e.Kind != "" {
			t.Errorf("entry %s keeps the legacy kind %q", e.Date, e.Kind)
		}
		if _, dup := got[e.Date]; dup {
			t.Errorf("date %s appears twice after the merge", e.Date)
		}
		got[e.Date] = e.Hours
	}
	if got["2026-09-01"] != 8 {
		t.Errorf("01.09. = %v, want 8 (the booked actual wins)", got["2026-09-01"])
	}
	if got["2026-09-02"] != 5 {
		t.Errorf("02.09. = %v, want 5 (same-kind hours are summed)", got["2026-09-02"])
	}
	if _, ok := got["2026-09-03"]; ok {
		t.Error("a zero-hour entry survived the merge")
	}
}

// Mutate is the safe write path: a rejected change must leave neither the
// in-memory document nor the file behind in a half-applied state.
func TestMutateRollsBackOnInvalidData(t *testing.T) {
	s, path := newStore(t)
	before := s.Snapshot()

	err := s.Mutate(func(d *models.Data) error {
		d.Projects = append(d.Projects, models.Project{
			ID: "broken", Name: "", BudgetHours: -5, Active: true, FiscalYear: d.Settings.Year,
		})
		return nil
	})
	if err == nil {
		t.Fatal("Mutate accepted a project without a name and with a negative budget")
	}
	if got := len(s.Snapshot().Projects); got != len(before.Projects) {
		t.Errorf("%d projects after the failed write, want %d", got, len(before.Projects))
	}

	b, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatalf("read: %v", readErr)
	}
	var onDisk models.Data
	if err := json.Unmarshal(b, &onDisk); err != nil {
		t.Fatalf("the file is no longer valid JSON: %v", err)
	}
	for _, p := range onDisk.Projects {
		if p.ID == "broken" {
			t.Error("the rejected project was persisted anyway")
		}
	}
}

// Changing the vacation days has to move the vacation project's budget with
// them, without touching anything the user configured.
func TestVacationBudgetFollowsTheSettings(t *testing.T) {
	s, _ := newStore(t)
	year := s.Snapshot().Settings.Year

	if err := s.Mutate(func(d *models.Data) error {
		d.FiscalYears[year] = models.FiscalYearSettings{VacationDays: 27}
		return nil
	}); err != nil {
		t.Fatalf("Mutate: %v", err)
	}
	for _, p := range s.Snapshot().Projects {
		if p.IsVacation() && p.FiscalYear == year {
			if p.BudgetHours != 27*8 {
				t.Errorf("vacation budget = %v, want %v", p.BudgetHours, 27*8)
			}
			if p.Color != models.VacationColor || p.Name == "" {
				t.Errorf("vacation project lost its identity: %+v", p)
			}
		}
	}
}

// A stored document has to survive a reload byte for byte in meaning.
func TestPersistAndReloadRoundTrip(t *testing.T) {
	s, path := newStore(t)
	year := s.Snapshot().Settings.Year

	if err := s.Mutate(func(d *models.Data) error {
		d.Projects = append(d.Projects, models.Project{
			ID: "p1", AssignmentID: "5641245", Name: "Alpha", BudgetHours: 120.5,
			Color: "#2563eb", Active: true, FiscalYear: year,
			StartDate: "2026-09-01", EndDate: "2027-03-31",
		})
		d.Entries = append(d.Entries, models.Entry{Date: "2026-09-01", ProjectID: "p1", Hours: 7.5})
		return nil
	}); err != nil {
		t.Fatalf("Mutate: %v", err)
	}
	want := s.Snapshot()

	reopened, err := New(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got := reopened.Snapshot()

	if len(got.Projects) != len(want.Projects) || len(got.Entries) != len(want.Entries) {
		t.Fatalf("reloaded %d projects / %d entries, want %d/%d",
			len(got.Projects), len(got.Entries), len(want.Projects), len(want.Entries))
	}
	for i := range want.Projects {
		if got.Projects[i] != want.Projects[i] {
			t.Errorf("project %d changed on reload:\n got %+v\nwant %+v", i, got.Projects[i], want.Projects[i])
		}
	}
	for i := range want.Entries {
		if got.Entries[i] != want.Entries[i] {
			t.Errorf("entry %d changed on reload: got %+v, want %+v", i, got.Entries[i], want.Entries[i])
		}
	}
	if got.FiscalYears[year] != want.FiscalYears[year] {
		t.Errorf("FY settings changed on reload: got %+v, want %+v", got.FiscalYears[year], want.FiscalYears[year])
	}
}

// A snapshot is a copy: mutating it must never reach the store.
func TestSnapshotIsIsolated(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Mutate(func(d *models.Data) error {
		d.Projects = append(d.Projects, models.Project{
			ID: "p1", AssignmentID: "1", Name: "Alpha", BudgetHours: 10,
			Color: "#2563eb", Active: true, FiscalYear: d.Settings.Year,
		})
		return nil
	}); err != nil {
		t.Fatalf("Mutate: %v", err)
	}

	snap := s.Snapshot()
	snap.Projects[0].Name = "tampered"
	snap.Projects = append(snap.Projects, models.Project{ID: "extra"})
	snap.FiscalYears[9999] = models.FiscalYearSettings{VacationDays: 1}

	fresh := s.Snapshot()
	if fresh.Projects[0].Name == "tampered" {
		t.Error("mutating a snapshot changed the store")
	}
	if len(fresh.Projects) != len(snap.Projects)-1 {
		t.Error("appending to a snapshot changed the store")
	}
	if _, ok := fresh.FiscalYears[9999]; ok {
		t.Error("writing to a snapshot's FY map changed the store")
	}
}
