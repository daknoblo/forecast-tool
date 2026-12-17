package models

import (
	"fmt"
	"math/rand"
	"strings"
	"time"

	"github.com/daknoblo/forecast-tool/internal/i18n"
)

// Entry kinds are a legacy concept retained only to migrate old documents:
// hours are now classified as booked or forecast purely by their date relative
// to today (past = booked, today/future = forecast). See storage.normalize.
const (
	KindForecast = "forecast"
	KindActual   = "actual"
)

// MinYear and MaxYear bound any fiscal-year anchor accepted from user input.
const (
	MinYear = 2000
	MaxYear = 2100
)

// ValidYear reports whether y is a plausible fiscal-year anchor year.
func ValidYear(y int) bool {
	return y >= MinYear && y <= MaxYear
}

// Settings holds global configuration that is shared across all fiscal years.
// Per-fiscal-year values (target hours, vacation, standard tasks) live in
// Data.FiscalYears instead, keyed by the FY anchor year.
type Settings struct {
	Language                  string  `json:"language"`
	Year                      int     `json:"year"`         // currently active FY anchor year
	FederalState              string  `json:"federalState"` // e.g. "BY", "BW", "BE" ...
	WeeklyTargetHours         float64 `json:"weeklyTargetHours"`
	FiscalYearStartMonth      int     `json:"fiscalYearStartMonth"` // 1-12; 7 = July (default). 1 == calendar year
	DashboardRange            string  `json:"dashboardRange"`
	MonthPlanningPrompt       string  `json:"monthPlanningPrompt,omitempty"`
	MonthPlanningSystemPrompt string  `json:"monthPlanningSystemPrompt,omitempty"`

	// AI holds the selected deployment and legacy manual endpoint for analysis
	// and planning previews. Foundry identity comes from the environment.
	AI AISettings `json:"ai"`

	// Utilization configures the booking traffic-light thresholds and labels
	// (global, shared across all fiscal years).
	Utilization UtilizationSettings `json:"utilization"`

	// Legacy field retained only for migrating old documents into FiscalYears.
	// It is no longer read once a per-FY entry exists. Deprecated.
	AnnualVacationDays int `json:"annualVacationDays,omitempty"`
}

// AISettings configures the remote AI endpoint (e.g. an Azure AI Foundry
// model-router exposing an Azure OpenAI-compatible chat-completions API).
// The secret API key is provided via the FORECAST_AI_API_KEY environment
// variable, not stored here. APIKey is retained only for backward-compatible
// reading of old documents and is no longer written.
type AISettings struct {
	Endpoint   string `json:"endpoint"`          // manual base URL; overridden by Foundry discovery
	APIKey     string `json:"apiKey,omitempty"`  // deprecated: prefer FORECAST_AI_API_KEY env var
	Deployment string `json:"deployment"`        // deployment / model-router name
	Account    string `json:"account,omitempty"` // Foundry account holding Deployment; empty for legacy selections
	APIVersion string `json:"apiVersion"`        // e.g. 2024-10-21
}

// UtilizationSettings configures the booking traffic-light ("Ampel"). The four
// tiers are derived from three weekly-hour thresholds; each tier carries a
// freely editable label shown in the week/overview tables.
//
//	hours <= MinHours              -> "min"     (blue, arrow down)
//	MinHours < hours <= OptimalHours -> "optimal" (green, OK)
//	OptimalHours < hours < OverHours -> "high"    (orange, arrow up)
//	hours >= OverHours             -> "over"    (red, X)
type UtilizationSettings struct {
	MinHours     float64 `json:"minHours"`     // lower bound (below the target burn rate)
	OptimalHours float64 `json:"optimalHours"` // optimal weekly hours
	OverHours    float64 `json:"overHours"`    // overbooked threshold
	MinLabel     string  `json:"minLabel"`
	OptimalLabel string  `json:"optimalLabel"`
	HighLabel    string  `json:"highLabel"`
	OverLabel    string  `json:"overLabel"`
}

// LegacyMinLabel is the previous default for UtilizationSettings.MinLabel;
// storage.normalize replaces it so existing documents pick up the new wording.
const LegacyMinLabel = "Burnrate Minimum"

// DefaultMinLabel names the status for a week below the target burn rate.
const DefaultMinLabel = "Soll Burnrate unterschritten"

// DefaultUtilization returns the standard traffic-light thresholds and labels.
func DefaultUtilization() UtilizationSettings {
	return UtilizationSettings{
		MinHours:     26,
		OptimalHours: 40,
		OverHours:    60,
		MinLabel:     DefaultMinLabel,
		OptimalLabel: "Optimal",
		HighLabel:    "Zu hoch",
		OverLabel:    "Überbucht",
	}
}

// UtilStatus is the classified booking status for a number of weekly hours.
// Key is one of "min", "optimal", "high", "over" and drives the dot's color and
// symbol in the templates.
type UtilStatus struct {
	Key   string  // min | optimal | high | over
	Label string  // user-defined label
	Hours float64 // the hours that were classified
}

// ClassifyUtilization maps weekly booked hours to a traffic-light status using
// the configured thresholds, falling back to the defaults when unset.
func (s Settings) ClassifyUtilization(hours float64) UtilStatus {
	u := s.Utilization
	if u.MinHours == 0 && u.OptimalHours == 0 && u.OverHours == 0 {
		u = DefaultUtilization()
	}
	display := func(value, fallback string) string {
		label := labelOr(value, fallback)
		if label == fallback {
			return i18n.Text(s.Language, label)
		}
		return label
	}
	switch {
	case hours <= u.MinHours:
		return UtilStatus{Key: "min", Label: display(u.MinLabel, DefaultMinLabel), Hours: hours}
	case hours <= u.OptimalHours:
		return UtilStatus{Key: "optimal", Label: display(u.OptimalLabel, "Optimal"), Hours: hours}
	case hours < u.OverHours:
		return UtilStatus{Key: "high", Label: display(u.HighLabel, "Zu hoch"), Hours: hours}
	default:
		return UtilStatus{Key: "over", Label: display(u.OverLabel, "Überbucht"), Hours: hours}
	}
}

// labelOr returns s trimmed, or def if s is blank.
func labelOr(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

// IsHexColor reports whether s is a #RGB or #RRGGBB hex colour string.
func IsHexColor(s string) bool {
	if len(s) != 4 && len(s) != 7 {
		return false
	}
	if s[0] != '#' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isHexDigit(s[i]) {
			return false
		}
	}
	return true
}

// isHexDigit reports whether c is a hexadecimal digit (0-9, a-f, A-F).
func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// FiscalYearSettings holds configuration that changes from one fiscal year to
// the next. It describes the hour budget of the year top-down: gross weekday
// hours minus vacation, public holidays and standard tasks leave the hours that
// actually have to be delivered - and those are the FY goal.
type FiscalYearSettings struct {
	// WeekdayHours overrides the gross FY hours (weekdays * 8h). 0 keeps the
	// value derived from the calendar.
	WeekdayHours float64 `json:"weekdayHours,omitempty"`
	VacationDays int     `json:"vacationDays"` // planned vacation days (8h each)
	// HolidayDays overrides the public holidays of the configured federal state.
	// A pointer, because 0 is a meaningful override.
	HolidayDays       *int    `json:"holidayDays,omitempty"`
	StandardTaskLabel string  `json:"standardTaskLabel"` // free-text label for recurring standard tasks
	StandardTaskHours float64 `json:"standardTaskHours"` // hours deducted like holidays/vacation

	// Deprecated: vacation used to be split per FY half. Still read so existing
	// data files migrate, and cleared on the next save.
	VacationDaysH1 int `json:"vacationDaysH1,omitempty"`
	VacationDaysH2 int `json:"vacationDaysH2,omitempty"`
}

// Project is a thing time is forecasted against, constrained by a budget.
// Projects belong to exactly one fiscal year (FiscalYear holds the FY anchor
// year); a project running across two fiscal years is created anew per FY.
//
// StartDate and EndDate (inclusive, ISO YYYY-MM-DD) bound the planned booking
// window. An empty value defaults to the fiscal-year start/end respectively, so
// an unbounded project spans the whole FY. The window never blocks a write:
// hours outside it stay editable and are only flagged as out-of-window.
type Project struct {
	ID           string  `json:"id"`
	AssignmentID string  `json:"assignmentId,omitempty"` // external assignment identifier, e.g. 5641245
	Name         string  `json:"name"`
	BudgetHours  float64 `json:"budgetHours"`
	Color        string  `json:"color"`
	Active       bool    `json:"active"`
	FiscalYear   int     `json:"fiscalYear"`
	StartDate    string  `json:"startDate,omitempty"` // inclusive, empty = FY start
	EndDate      string  `json:"endDate,omitempty"`   // inclusive, empty = FY end
	System       string  `json:"system,omitempty"`    // "" or "vacation" (auto-managed, non-deletable)
}

// Bookable reports whether the given ISO date lies within the project's planned
// booking window. It drives warnings and UI hints only - booking outside the
// window is allowed. Empty window bounds are treated as open (FY start/end). ISO
// date strings compare lexicographically, so no parsing is required.
func (p Project) Bookable(isoDate string) bool {
	if p.StartDate != "" && isoDate < p.StartDate {
		return false
	}
	if p.EndDate != "" && isoDate > p.EndDate {
		return false
	}
	return true
}

// ProjectsForFY returns the projects belonging to the given fiscal-year anchor.
func ProjectsForFY(ps []Project, year int) []Project {
	out := make([]Project, 0, len(ps))
	for _, p := range ps {
		if p.FiscalYear == year {
			out = append(out, p)
		}
	}
	return out
}

// VacationSystem marks the auto-managed, non-deletable vacation project of a
// fiscal year. Apart from its budget (derived from the configured vacation
// days) it behaves like any other project: it is editable and its imported
// hours count towards weekly utilization, but not the FY goal. Monthly planning
// treats those hours as an absence that reduces bookable capacity.
const VacationSystem = "vacation"

// VacationColor is the fixed colour of the vacation project so it is visually
// distinct from real projects.
const VacationColor = "#64748b"

// vacationDayHours is the number of hours credited per planned vacation day.
const vacationDayHours = 8.0

// IsVacation reports whether the project is the auto-managed vacation project.
func (p Project) IsVacation() bool { return p.System == VacationSystem }

// VacationProjectID returns the stable ID of the vacation project of a FY.
func VacationProjectID(year int) string {
	return fmt.Sprintf("vacation-%d", year)
}

// VacationBudgetHours returns the vacation budget derived from the per-FY
// settings: vacation days * 8h.
func (fy FiscalYearSettings) VacationBudgetHours() float64 {
	return float64(fy.VacationDays) * vacationDayHours
}

// MigrateVacationDays folds the deprecated per-half vacation days into the
// single total and reports whether anything changed.
func (fy *FiscalYearSettings) MigrateVacationDays() bool {
	if fy.VacationDaysH1 == 0 && fy.VacationDaysH2 == 0 {
		return false
	}
	if fy.VacationDays == 0 {
		fy.VacationDays = fy.VacationDaysH1 + fy.VacationDaysH2
	}
	fy.VacationDaysH1, fy.VacationDaysH2 = 0, 0
	return true
}

// EnsureVacationProject makes sure a non-deletable vacation project exists for
// the given fiscal year and keeps its budget in sync with the FY settings
// (vacation days * 8h). All other fields stay under the user's control. It
// returns true when it created or changed anything so callers can decide
// whether to persist.
func EnsureVacationProject(d *Data, year int) bool {
	if !ValidYear(year) {
		return false
	}
	budget := d.FYFor(year).VacationBudgetHours()
	for i := range d.Projects {
		p := &d.Projects[i]
		if p.FiscalYear == year && p.IsVacation() {
			changed := false
			if p.BudgetHours != budget {
				p.BudgetHours = budget
				changed = true
			}
			if p.Name == "" {
				p.Name = "Urlaub"
				changed = true
			}
			return changed
		}
	}
	d.Projects = append(d.Projects, Project{
		ID:          VacationProjectID(year),
		Name:        "Urlaub",
		BudgetHours: budget,
		Color:       VacationColor,
		Active:      true,
		FiscalYear:  year,
		System:      VacationSystem,
	})
	return true
}

// Entry is the number of hours for a project on a specific day. Date is stored
// as an ISO date string (YYYY-MM-DD). There is a single hours value per day and
// project; whether it counts as "booked" or "forecast" is derived from the date
// (past = booked, today/future = forecast), never stored.
//
// Kind is a deprecated, migration-only field: old documents distinguished
// forecast and actual entries. It is read once so those can be collapsed into a
// single value (see storage.normalize) and is never written back.
type Entry struct {
	Date      string  `json:"date"`
	ProjectID string  `json:"projectId"`
	Hours     float64 `json:"hours"`
	Kind      string  `json:"kind,omitempty"` // deprecated: legacy forecast/actual marker, migration only
}

// Data is the full persisted document.
type Data struct {
	Settings         Settings                   `json:"settings"`
	FiscalYears      map[int]FiscalYearSettings `json:"fiscalYears"`
	Projects         []Project                  `json:"projects"`
	Entries          []Entry                    `json:"entries"`
	SavedMonthPlans  map[string]string          `json:"savedMonthPlans,omitempty"`
	ForecastAccuracy map[int]ForecastAccuracy   `json:"forecastAccuracy,omitempty"`
}

const MaxMonthPlanningPrompt = 8000

// DefaultFiscalYearStartMonth is the month a fiscal year starts in unless the
// user configures another one (7 = July).
const DefaultFiscalYearStartMonth = 7

// DefaultData returns a sensible empty document for first start. The year is
// the fiscal-year anchor the caller wants to start with.
func DefaultData(year int) Data {
	return Data{
		Settings: Settings{
			Language:             i18n.German,
			Year:                 year,
			FederalState:         "SN",
			WeeklyTargetHours:    40,
			FiscalYearStartMonth: DefaultFiscalYearStartMonth,
			DashboardRange:       DefaultDashboardRange,
			Utilization:          DefaultUtilization(),
		},
		FiscalYears: map[int]FiscalYearSettings{},
		Projects:    []Project{},
		Entries:     []Entry{},
	}
}

// DefaultFYSettings returns the default per-fiscal-year values used to pre-fill
// a fiscal year that has not been configured yet.
func DefaultFYSettings() FiscalYearSettings {
	return FiscalYearSettings{
		VacationDays:      30,
		StandardTaskHours: 250,
	}
}

// FYFor returns the stored settings for the given fiscal-year anchor year. When
// no per-FY entry exists yet it falls back to the legacy global fields, or to
// the standard defaults, so an unconfigured year starts from sensible values.
func (d Data) FYFor(year int) FiscalYearSettings {
	if fy, ok := d.FiscalYears[year]; ok {
		fy.MigrateVacationDays()
		return fy
	}
	if d.Settings.AnnualVacationDays > 0 {
		return FiscalYearSettings{VacationDays: d.Settings.AnnualVacationDays}
	}
	return DefaultFYSettings()
}

// CurrentFY returns the per-FY settings for the active fiscal year.
func (d Data) CurrentFY() FiscalYearSettings {
	return d.FYFor(d.Settings.Year)
}

// Validate checks a document for structural and referential integrity. It is
// used before persisting data that was edited directly as JSON, so bad input
// is rejected instead of corrupting the store.
func Validate(d Data) error {
	return validate(d, nil)
}

// ValidateMutation preserves strict document integrity checks but tolerates
// local validation errors in projects that are byte-for-byte unchanged.
func ValidateMutation(before, after Data) error {
	unchanged := make(map[Project]bool, len(before.Projects))
	for _, p := range before.Projects {
		unchanged[p] = true
	}
	return validate(after, unchanged)
}

// ProjectWarnings exposes pre-existing local project errors for repair in the UI.
func ProjectWarnings(d Data) []string {
	var warnings []string
	for i, p := range d.Projects {
		if err := validateProject(p, i); err != nil {
			warnings = append(warnings, err.Error())
		}
	}
	return warnings
}

func validate(d Data, unchanged map[Project]bool) error {
	if d.Settings.Language != "" && !i18n.Valid(d.Settings.Language) {
		return fmt.Errorf("Ungültige Sprache; erlaubt sind de und en")
	}
	for year, accuracy := range d.ForecastAccuracy {
		if !ValidYear(year) {
			return fmt.Errorf("Ungültiges Fiskaljahr der Forecast Accuracy: %d", year)
		}
		if err := accuracy.Validate(); err != nil {
			return err
		}
	}
	if len([]rune(d.Settings.MonthPlanningPrompt)) > MaxMonthPlanningPrompt {
		return fmt.Errorf("Der Planungsprompt darf höchstens %d Zeichen enthalten", MaxMonthPlanningPrompt)
	}
	if len([]rune(d.Settings.MonthPlanningSystemPrompt)) > MaxMonthPlanningPrompt {
		return fmt.Errorf("Der Systemprompt darf höchstens %d Zeichen enthalten", MaxMonthPlanningPrompt)
	}
	for month, savedAt := range d.SavedMonthPlans {
		if date, err := time.Parse("2006-01", month); err != nil || !ValidYear(date.Year()) {
			return fmt.Errorf("Ungültiger Monat in savedMonthPlans")
		}
		if _, err := time.Parse(time.RFC3339, savedAt); err != nil {
			return fmt.Errorf("Ungültiger Speicherzeitpunkt in savedMonthPlans")
		}
	}
	if !ValidYear(d.Settings.Year) {
		return fmt.Errorf("settings.year %d liegt außerhalb von %d–%d", d.Settings.Year, MinYear, MaxYear)
	}
	if d.Settings.FiscalYearStartMonth != 0 && (d.Settings.FiscalYearStartMonth < 1 || d.Settings.FiscalYearStartMonth > 12) {
		return fmt.Errorf("settings.fiscalYearStartMonth %d muss zwischen 1 und 12 liegen", d.Settings.FiscalYearStartMonth)
	}
	if d.Settings.WeeklyTargetHours < 0 {
		return fmt.Errorf("settings.weeklyTargetHours darf nicht negativ sein")
	}
	if key := d.Settings.DashboardRange; key != "" && !ValidDashboardRange(key) {
		return fmt.Errorf("settings.dashboardRange ist kein gültiger Dashboard-Zeitraum")
	}
	if ep := strings.TrimSpace(d.Settings.AI.Endpoint); ep != "" && !strings.HasPrefix(ep, "http://") && !strings.HasPrefix(ep, "https://") {
		return fmt.Errorf("settings.ai.endpoint muss mit http:// oder https:// beginnen")
	}
	u := d.Settings.Utilization
	if u.MinHours < 0 || u.OptimalHours < 0 || u.OverHours < 0 {
		return fmt.Errorf("settings.utilization: Schwellenwerte dürfen nicht negativ sein")
	}

	ids := make(map[string]bool, len(d.Projects))
	// An assignment is pooled across fiscal years, so it must appear at most
	// once per fiscal year - otherwise its hours and budget would count twice.
	assignments := make(map[string]string, len(d.Projects))
	for i, p := range d.Projects {
		if strings.TrimSpace(p.ID) == "" {
			return fmt.Errorf("projects[%d]: id darf nicht leer sein", i)
		}
		if ids[p.ID] {
			return fmt.Errorf("projects[%d]: doppelte id %q", i, p.ID)
		}
		ids[p.ID] = true
		if a := strings.ToLower(strings.TrimSpace(p.AssignmentID)); a != "" {
			key := fmt.Sprintf("%d|%s", p.FiscalYear, a)
			if first, dup := assignments[key]; dup {
				return fmt.Errorf("projects[%d] (%s): assignmentId %q ist im Fiskaljahr %d bereits von %q belegt",
					i, p.Name, p.AssignmentID, p.FiscalYear, first)
			}
			assignments[key] = p.Name
		}
		if !unchanged[p] {
			if err := validateProject(p, i); err != nil {
				return err
			}
		}
	}

	for i, e := range d.Entries {
		if _, err := time.Parse("2006-01-02", e.Date); err != nil {
			return fmt.Errorf("entries[%d]: date %q ist kein gültiges Datum (YYYY-MM-DD)", i, e.Date)
		}
		if strings.TrimSpace(e.ProjectID) == "" {
			return fmt.Errorf("entries[%d] (%s): projectId darf nicht leer sein", i, e.Date)
		}
		if !ids[e.ProjectID] {
			return fmt.Errorf("entries[%d] (%s): projectId %q verweist auf kein existierendes Projekt", i, e.Date, e.ProjectID)
		}
		if e.Hours < 0 {
			return fmt.Errorf("entries[%d] (%s): hours darf nicht negativ sein", i, e.Date)
		}
	}

	for year, fy := range d.FiscalYears {
		if !ValidYear(year) {
			return fmt.Errorf("fiscalYears: Schlüssel %d liegt außerhalb von %d–%d", year, MinYear, MaxYear)
		}
		if fy.VacationDays < 0 || fy.VacationDays > 366 {
			return fmt.Errorf("fiscalYears[%d]: Urlaubstage müssen zwischen 0 und 366 liegen", year)
		}
		if fy.HolidayDays != nil && (*fy.HolidayDays < 0 || *fy.HolidayDays > 366) {
			return fmt.Errorf("fiscalYears[%d]: Feiertage müssen zwischen 0 und 366 liegen", year)
		}
		if fy.WeekdayHours < 0 {
			return fmt.Errorf("fiscalYears[%d]: weekdayHours darf nicht negativ sein", year)
		}
		if fy.StandardTaskHours < 0 {
			return fmt.Errorf("fiscalYears[%d]: standardTaskHours darf nicht negativ sein", year)
		}
	}
	return nil
}

func validateProject(p Project, i int) error {
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("projects[%d] (%s): name darf nicht leer sein", i, p.ID)
	}
	if p.BudgetHours < 0 {
		return fmt.Errorf("projects[%d] (%s): budgetHours darf nicht negativ sein", i, p.Name)
	}
	if len([]rune(p.AssignmentID)) > 100 {
		return fmt.Errorf("projects[%d] (%s): assignmentId ist zu lang (max. 100 Zeichen)", i, p.Name)
	}
	if p.System != "" && p.System != VacationSystem {
		return fmt.Errorf("projects[%d] (%s): system %q ist ungültig (nur %q erlaubt)", i, p.Name, p.System, VacationSystem)
	}
	if p.Color != "" && !IsHexColor(p.Color) {
		return fmt.Errorf("projects[%d] (%s): color %q ist keine gültige Hex-Farbe (#rgb oder #rrggbb)", i, p.Name, p.Color)
	}
	if p.FiscalYear != 0 && !ValidYear(p.FiscalYear) {
		return fmt.Errorf("projects[%d] (%s): fiscalYear %d liegt außerhalb von %d–%d", i, p.Name, p.FiscalYear, MinYear, MaxYear)
	}
	var ps, pe time.Time
	if strings.TrimSpace(p.StartDate) != "" {
		t, err := time.Parse("2006-01-02", p.StartDate)
		if err != nil {
			return fmt.Errorf("projects[%d] (%s): startDate %q ist kein gültiges Datum (YYYY-MM-DD)", i, p.Name, p.StartDate)
		}
		ps = t
	}
	if strings.TrimSpace(p.EndDate) != "" {
		t, err := time.Parse("2006-01-02", p.EndDate)
		if err != nil {
			return fmt.Errorf("projects[%d] (%s): endDate %q ist kein gültiges Datum (YYYY-MM-DD)", i, p.Name, p.EndDate)
		}
		pe = t
	}
	if !ps.IsZero() && !pe.IsZero() && pe.Before(ps) {
		return fmt.Errorf("projects[%d] (%s): endDate %q liegt vor startDate %q", i, p.Name, p.EndDate, p.StartDate)
	}
	return nil
}

// Palette is a set of high-contrast, visually distinct colors used to
// auto-assign a color to new projects.
var Palette = []string{
	"#e6194b", // red
	"#3cb44b", // green
	"#4363d8", // blue
	"#f58231", // orange
	"#911eb4", // purple
	"#008080", // teal
	"#f032e6", // magenta
	"#9a6324", // brown
	"#808000", // olive
	"#000075", // navy
	"#e67e22", // carrot
	"#2ecc71", // emerald
	"#c0392b", // pomegranate
	"#1abc9c", // turquoise
	"#34495e", // slate
	"#d35400", // pumpkin
	"#16a085", // green sea
	"#8e44ad", // wisteria
	"#2980b9", // strong blue
	"#27ae60", // nephritis
}

// RandomColor returns a random color from the palette, preferring colors not
// already present in used. If every palette color is taken, it falls back to a
// random palette color.
func RandomColor(used []string) string {
	taken := make(map[string]bool, len(used))
	for _, c := range used {
		taken[strings.ToLower(strings.TrimSpace(c))] = true
	}
	avail := make([]string, 0, len(Palette))
	for _, c := range Palette {
		if !taken[strings.ToLower(c)] {
			avail = append(avail, c)
		}
	}
	if len(avail) == 0 {
		avail = Palette
	}
	return avail[rand.Intn(len(avail))] // #nosec G404 -- colour selection is cosmetic, not security-sensitive
}
