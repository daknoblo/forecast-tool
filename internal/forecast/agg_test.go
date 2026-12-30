package forecast

import (
	"testing"
	"time"

	"github.com/daknoblo/forecast-tool/internal/holidays"
	"github.com/daknoblo/forecast-tool/internal/models"
)

func intPtr(v int) *int { return &v }

func sampleData() models.Data {
	return models.Data{
		Settings: models.Settings{Year: 2026, FederalState: "BY", WeeklyTargetHours: 40, FiscalYearStartMonth: 1},
		Projects: []models.Project{
			{ID: "p1", Name: "Alpha", BudgetHours: 100, Active: true, FiscalYear: 2026},
			{ID: "p2", Name: "Beta", BudgetHours: 50, Active: true, FiscalYear: 2026},
		},
		Entries: []models.Entry{
			// Week 3 of 2026: Mon 2026-01-12 ... Fri 2026-01-16
			{Date: "2026-01-12", ProjectID: "p1", Hours: 8},
			{Date: "2026-01-13", ProjectID: "p1", Hours: 4},
			{Date: "2026-01-13", ProjectID: "p2", Hours: 4},
			{Date: "2026-01-14", ProjectID: "p2", Hours: 6},
		},
	}
}

func TestYearWeekTotals(t *testing.T) {
	d := sampleData()
	cal := holidays.New(2026, "BY")
	ys := BuildYearSummary(d, cal)
	wv := ys.WeekTotals[2]

	if wv.Label != "FYW 3 · KW03" {
		t.Errorf("week label = %q", wv.Label)
	}
	if wv.Hours != 22 {
		t.Fatalf("week total = %v, want 22", wv.Hours)
	}
	if wv.UtilizationPct != 55 {
		t.Errorf("utilization = %v, want 55", wv.UtilizationPct)
	}
	if wv.Month != "2026-01" {
		t.Errorf("calendar month = %s, want 2026-01", wv.Month)
	}
}

func TestYearSummaryRemaining(t *testing.T) {
	d := sampleData()
	ys := BuildYearSummary(d, holidays.New(2026, "BY"))
	if ys.TotalHours != 22 {
		t.Fatalf("year total = %v, want 22", ys.TotalHours)
	}
	var alpha, beta ProjectSummary
	for _, p := range ys.Projects {
		switch p.Project.ID {
		case "p1":
			alpha = p
		case "p2":
			beta = p
		}
	}
	if alpha.Consumed != 12 || alpha.Remaining != 88 {
		t.Errorf("alpha consumed/remaining = %v/%v, want 12/88", alpha.Consumed, alpha.Remaining)
	}
	if beta.Consumed != 10 || beta.Remaining != 40 {
		t.Errorf("beta consumed/remaining = %v/%v, want 10/40", beta.Consumed, beta.Remaining)
	}
}

// The dashboard roll-ups describe the assignment work of the fiscal year, so the
// vacation project must not inflate the budget or the planned hours - otherwise
// TotalRemaining (budget minus booked minus forecast) would be meaningless.
func TestYearTotalsExcludeVacation(t *testing.T) {
	d := vacationData()
	ys := BuildYearSummary(d, holidays.New(2026, "BY"))

	if len(ys.Projects) != 2 {
		t.Fatalf("summary covers %d projects, want 2 (vacation still has its own row)", len(ys.Projects))
	}
	// p1 has a 100h budget and 8h booked; the vacation project adds 240h budget
	// and 16h of planned vacation, none of which may show up in the totals.
	if ys.TotalBudget != 100 {
		t.Errorf("TotalBudget = %v, want 100 (vacation budget excluded)", ys.TotalBudget)
	}
	if ys.TotalAvailable != 100 {
		t.Errorf("TotalAvailable = %v, want 100", ys.TotalAvailable)
	}
	if ys.TotalHours != 8 {
		t.Errorf("TotalHours = %v, want 8 (vacation hours excluded)", ys.TotalHours)
	}
	if ys.TotalRemaining != 92 {
		t.Errorf("TotalRemaining = %v, want 92 (100 - 8)", ys.TotalRemaining)
	}
	if ys.TotalActual+ys.TotalForecast != ys.TotalHours {
		t.Errorf("TotalActual+TotalForecast = %v, want %v", ys.TotalActual+ys.TotalForecast, ys.TotalHours)
	}
}

// An assignment may run across several fiscal years. The project is re-created
// per fiscal year and carries the assignment's total budget again, so the hours
// already booked in earlier years must be deducted instead of being granted a
// second time.
func TestAssignmentCarryOverAcrossFiscalYears(t *testing.T) {
	d := models.Data{
		Settings: models.Settings{Year: 2027, FederalState: "BY", WeeklyTargetHours: 40, FiscalYearStartMonth: 1},
		Projects: []models.Project{
			{ID: "old", AssignmentID: "5641245", Name: "Alpha", BudgetHours: 100, Active: true, FiscalYear: 2026},
			{ID: "new", AssignmentID: "5641245", Name: "Alpha", BudgetHours: 100, Active: true, FiscalYear: 2027},
			{ID: "solo", AssignmentID: "9999999", Name: "Beta", BudgetHours: 100, Active: true, FiscalYear: 2027},
		},
		Entries: []models.Entry{
			{Date: "2026-01-12", ProjectID: "old", Hours: 40}, // burned in the previous FY
			{Date: "2027-01-11", ProjectID: "new", Hours: 10},
			{Date: "2027-01-12", ProjectID: "solo", Hours: 10},
		},
	}
	ys := BuildYearSummary(d, holidays.New(2027, "BY"))

	if len(ys.Projects) != 2 {
		t.Fatalf("summary covers %d projects, want 2 (only FY 2027)", len(ys.Projects))
	}
	if !ys.HasCarryOver {
		t.Error("HasCarryOver = false, want true")
	}
	if ys.TotalCarryOver != 40 {
		t.Errorf("TotalCarryOver = %v, want 40", ys.TotalCarryOver)
	}

	var cont, solo ProjectSummary
	for _, ps := range ys.Projects {
		switch ps.Project.ID {
		case "new":
			cont = ps
		case "solo":
			solo = ps
		}
	}

	if cont.CarryOver != 40 {
		t.Errorf("continued CarryOver = %v, want 40", cont.CarryOver)
	}
	if cont.AvailableBudget != 60 {
		t.Errorf("continued AvailableBudget = %v, want 60 (100 - 40)", cont.AvailableBudget)
	}
	if cont.Remaining != 50 {
		t.Errorf("continued Remaining = %v, want 50 (100 - 40 - 10)", cont.Remaining)
	}
	if cont.UtilizationPct != 50 {
		t.Errorf("continued UtilizationPct = %v, want 50", cont.UtilizationPct)
	}
	// The bars of the budgets table measure this fiscal year, so they run
	// against the available budget (60 h), not the full assignment budget.
	if cont.PlannedPct != round1(10.0/60*100) {
		t.Errorf("continued PlannedPct = %v, want %v (10 of 60 h available)",
			cont.PlannedPct, round1(10.0/60*100))
	}
	if cont.CarryOverPct != 40 {
		t.Errorf("continued CarryOverPct = %v, want 40 (40 of the 100 h budget)", cont.CarryOverPct)
	}
	// The burn rate must be derived from the budget still available, not from
	// the full assignment budget.
	if cont.BurnPerWeek >= solo.BurnPerWeek {
		t.Errorf("continued BurnPerWeek = %v, want less than the untouched project's %v",
			cont.BurnPerWeek, solo.BurnPerWeek)
	}

	// An assignment that exists in one fiscal year only is unaffected.
	if solo.CarryOver != 0 || solo.AvailableBudget != 100 || solo.Remaining != 90 {
		t.Errorf("solo carry/available/remaining = %v/%v/%v, want 0/100/90",
			solo.CarryOver, solo.AvailableBudget, solo.Remaining)
	}
}

// An assignment whose earlier years already ate the whole budget has nothing
// available left, which must read as fully used instead of dividing by zero.
// The fiscal year is a past one, so every hour counts as booked.
func TestBudgetSharesWithExhaustedBudget(t *testing.T) {
	d := models.Data{
		Settings: models.Settings{Year: 2020, FederalState: "BY", WeeklyTargetHours: 40, FiscalYearStartMonth: 1},
		Projects: []models.Project{
			{ID: "old", AssignmentID: "X-1", Name: "Alpha", BudgetHours: 50, Active: true, FiscalYear: 2019},
			{ID: "new", AssignmentID: "X-1", Name: "Alpha", BudgetHours: 50, Active: true, FiscalYear: 2020},
		},
		Entries: []models.Entry{
			{Date: "2019-03-04", ProjectID: "old", Hours: 60},
			{Date: "2020-03-04", ProjectID: "new", Hours: 5},
		},
	}
	ys := BuildYearSummary(d, holidays.New(2020, "BY"))
	if len(ys.Projects) != 1 {
		t.Fatalf("summary covers %d projects, want 1", len(ys.Projects))
	}
	p := ys.Projects[0]
	if p.AvailableBudget != 0 {
		t.Errorf("AvailableBudget = %v, want 0 (carry-over is capped at the budget)", p.AvailableBudget)
	}
	if p.Remaining != -5 {
		t.Errorf("Remaining = %v, want -5", p.Remaining)
	}
	if p.PlannedPct != 100 || p.ActualPct != 100 {
		t.Errorf("planned/actual = %v/%v %%, want 100/100 with nothing available", p.PlannedPct, p.ActualPct)
	}
}

// Hours planned in a LATER fiscal year must not reduce the current year's
// budget: only earlier years are carried over.
func TestAssignmentCarryOverIgnoresLaterFiscalYears(t *testing.T) {
	d := models.Data{
		Settings: models.Settings{Year: 2026, FederalState: "BY", WeeklyTargetHours: 40, FiscalYearStartMonth: 1},
		Projects: []models.Project{
			{ID: "cur", AssignmentID: "5641245", Name: "Alpha", BudgetHours: 100, Active: true, FiscalYear: 2026},
			{ID: "next", AssignmentID: "5641245", Name: "Alpha", BudgetHours: 100, Active: true, FiscalYear: 2027},
		},
		Entries: []models.Entry{
			{Date: "2026-01-12", ProjectID: "cur", Hours: 10},
			{Date: "2027-01-11", ProjectID: "next", Hours: 40},
		},
	}
	ys := BuildYearSummary(d, holidays.New(2026, "BY"))
	if len(ys.Projects) != 1 {
		t.Fatalf("summary covers %d projects, want 1", len(ys.Projects))
	}
	if ys.Projects[0].CarryOver != 0 {
		t.Errorf("CarryOver = %v, want 0 (later fiscal years do not count)", ys.Projects[0].CarryOver)
	}
	if ys.Projects[0].Remaining != 90 {
		t.Errorf("Remaining = %v, want 90", ys.Projects[0].Remaining)
	}
}

// Hours belong to the fiscal year their DATE falls into, not to the fiscal year
// of the project row they were booked on. With a July start, everything up to
// 30 June stays in the old FY and everything from 1 July counts towards the new
// one — even when it was entered on the previous year's project.
func TestHoursSplitAtFiscalYearBoundary(t *testing.T) {
	d := models.Data{
		Settings: models.Settings{Year: 2027, FederalState: "BY", WeeklyTargetHours: 40, FiscalYearStartMonth: 7},
		Projects: []models.Project{
			{ID: "old", AssignmentID: "5641245", Name: "Alpha", BudgetHours: 200, Active: true, FiscalYear: 2026},
			{ID: "new", AssignmentID: "5641245", Name: "Alpha", BudgetHours: 200, Active: true, FiscalYear: 2027},
		},
		Entries: []models.Entry{
			// FY 2026 (ends 30.06.2026) — carry-over for FY 2027.
			{Date: "2026-06-29", ProjectID: "old", Hours: 5},
			// FY 2027 (01.07.2026-30.06.2027), but entered on the OLD project row:
			// the date decides, so these hours belong to FY 2027.
			{Date: "2026-07-01", ProjectID: "old", Hours: 7},
			{Date: "2026-09-01", ProjectID: "new", Hours: 10},
			// FY 2028 — already beyond the reviewed year.
			{Date: "2027-07-05", ProjectID: "new", Hours: 3},
		},
	}
	ys := BuildYearSummary(d, holidays.New(2027, "BY"))
	if len(ys.Projects) != 1 {
		t.Fatalf("summary covers %d projects, want 1", len(ys.Projects))
	}
	ps := ys.Projects[0]

	if ps.Consumed != 17 {
		t.Errorf("Consumed = %v, want 17 (7 booked on the old row + 10, both dated in FY 2027)", ps.Consumed)
	}
	if ps.CarryOver != 5 {
		t.Errorf("CarryOver = %v, want 5 (29.06.2026 is still FY 2026)", ps.CarryOver)
	}
	if ps.FutureFY != 3 {
		t.Errorf("FutureFY = %v, want 3 (05.07.2027 already belongs to FY 2028)", ps.FutureFY)
	}
	if ps.Remaining != 178 {
		t.Errorf("Remaining = %v, want 178 (200 - 5 - 17)", ps.Remaining)
	}
	if ys.TotalHours != 17 {
		t.Errorf("TotalHours = %v, want 17 (only hours inside the fiscal year)", ys.TotalHours)
	}
	if !ps.SpansFY || !ys.HasFYSplit {
		t.Errorf("SpansFY/HasFYSplit = %v/%v, want true/true", ps.SpansFY, ys.HasFYSplit)
	}

	want := []FYHours{
		{Year: 2026, Label: "FY 2026", Hours: 5, Past: true},
		{Year: 2027, Label: "FY 2027", Hours: 17, Current: true},
		{Year: 2028, Label: "FY 2028", Hours: 3},
	}
	if len(ps.FYSplit) != len(want) {
		t.Fatalf("FYSplit = %+v, want %d entries", ps.FYSplit, len(want))
	}
	for i, w := range want {
		if ps.FYSplit[i] != w {
			t.Errorf("FYSplit[%d] = %+v, want %+v", i, ps.FYSplit[i], w)
		}
	}
}

// Week-to-date measures the utilization reached since the fiscal year started
// against the evenly spread FY goal. Booking more than the average weekly burn
// rate pushes the value above 100 %; today never counts.
func TestBuildWeekToDate(t *testing.T) {
	now := time.Now().UTC().Truncate(24 * time.Hour)
	// Put the fiscal year around today so a few weeks of it are already over.
	startMonth := int(now.AddDate(0, -5, 0).Month())
	year := FiscalYearOf(now, startMonth)
	fyStart, _ := FiscalYear(year, startMonth)
	weeks := FYWeeks(year, startMonth)

	// Pick a gross value that spreads to exactly 20 h per fiscal-year week; the
	// target is the net of the hour configuration, so nothing may be deducted.
	const perWeek = 20.0
	d := models.Data{
		Settings: models.Settings{Year: year, FederalState: "BY", WeeklyTargetHours: 40, FiscalYearStartMonth: startMonth},
		FiscalYears: map[int]models.FiscalYearSettings{
			year: {WeekdayHours: perWeek * float64(weeks), HolidayDays: intPtr(0)},
		},
		Projects: []models.Project{
			{ID: "p1", Name: "Alpha", BudgetHours: 5000, Active: true, FiscalYear: year},
			{ID: models.VacationProjectID(year), Name: "Urlaub", BudgetHours: 240, Active: true, FiscalYear: year, System: models.VacationSystem},
		},
	}

	// Book twice the plan on every weekday that is already over, plus vacation
	// and a day that is still running - neither may count.
	todayISO := now.Format("2006-01-02")
	weekdays := 0
	for day := fyStart; day.Before(now); day = day.AddDate(0, 0, 1) {
		if wd := day.Weekday(); wd == time.Saturday || wd == time.Sunday {
			continue
		}
		weekdays++
		iso := day.Format("2006-01-02")
		d.Entries = append(d.Entries,
			models.Entry{Date: iso, ProjectID: "p1", Hours: 2 * perWeek / 5},
			models.Entry{Date: iso, ProjectID: models.VacationProjectID(year), Hours: 8},
		)
	}
	d.Entries = append(d.Entries, models.Entry{Date: todayISO, ProjectID: "p1", Hours: 99})

	wtd := BuildWeekToDate(d, holidays.New(year, "BY"))
	if weekdays == 0 { // the fiscal year starts today
		if wtd.HasData {
			t.Error("HasData = true, want false while no weekday is over")
		}
		return
	}
	if !wtd.HasData {
		t.Fatal("HasData = false, want true")
	}
	if wtd.TargetPerWeek != perWeek {
		t.Errorf("TargetPerWeek = %v, want %v", wtd.TargetPerWeek, perWeek)
	}
	if want := round1(float64(weekdays) / 5); wtd.ElapsedWeeks != want {
		t.Errorf("ElapsedWeeks = %v, want %v", wtd.ElapsedWeeks, want)
	}
	if want := round1(float64(weekdays) * 2 * perWeek / 5); wtd.Hours != want {
		t.Errorf("Hours = %v, want %v (vacation and today excluded)", wtd.Hours, want)
	}
	if wtd.PerWeek != 2*perWeek {
		t.Errorf("PerWeek = %v, want %v", wtd.PerWeek, 2*perWeek)
	}
	if wtd.DeltaPerWeek != perWeek {
		t.Errorf("DeltaPerWeek = %v, want %v h/week above plan", wtd.DeltaPerWeek, perWeek)
	}
	if wtd.RatePct != 200 {
		t.Errorf("RatePct = %v, want 200 (twice the evenly spread plan)", wtd.RatePct)
	}
}

func TestWeekToDateEightHourReference(t *testing.T) {
	now := time.Date(2026, 11, 20, 15, 0, 0, 0, time.UTC)
	d := models.Data{
		Settings: models.Settings{Year: 2027, FederalState: "SN", FiscalYearStartMonth: 11},
		FiscalYears: map[int]models.FiscalYearSettings{
			2027: {WeekdayHours: float64(FYWeeks(2027, 11)) * 20, HolidayDays: intPtr(0)},
		},
		Projects: []models.Project{
			{ID: "p", Name: "Work", Active: true, FiscalYear: 2027},
			{ID: "vac", Name: "Vacation", System: models.VacationSystem, FiscalYear: 2027},
			{ID: "vac2", Name: "Vacation 2", System: models.VacationSystem, FiscalYear: 2027},
		},
	}
	cal := holidays.New(2027, "SN")
	base := buildWeekToDate(d, cal, now)
	if !base.HasData || base.ReferenceHours != 104 || base.ReferenceRatePct != 185.5 || base.RatePct != 0 {
		t.Fatalf("reference with no bookings: %+v", base)
	}
	if otherState := buildWeekToDate(d, holidays.New(2027, "BY"), now); otherState.ReferenceHours != 112 || otherState.ReferenceRatePct != 200 {
		t.Fatalf("reference must follow the selected state's holidays: %+v", otherState)
	}
	d.Entries = []models.Entry{
		{Date: "2026-11-03", ProjectID: "vac", Hours: 8},
		{Date: "2026-11-04", ProjectID: "vac", Hours: 3},
		{Date: "2026-11-04", ProjectID: "vac2", Hours: 1},
		{Date: "2026-11-05", ProjectID: "vac", Hours: 12},
		{Date: "2026-11-18", ProjectID: "vac", Hours: 8}, // Saxony holiday: no double deduction
		{Date: "2026-11-07", ProjectID: "vac", Hours: 8}, // weekend
		{Date: "2026-10-30", ProjectID: "vac", Hours: 8}, // outside FY
		{Date: "2026-11-20", ProjectID: "vac", Hours: 8}, // today
		{Date: "2026-11-23", ProjectID: "vac", Hours: 8}, // future
		{Date: "2026-11-06", ProjectID: "missing", Hours: 8},
	}
	got := buildWeekToDate(d, cal, now)
	if got.ReferenceHours != 84 || got.ReferencePerWeek != 30 || got.ReferenceRatePct != 150 {
		t.Fatalf("holiday and vacation corrected reference: %+v", got)
	}
	if got.ElapsedWeeks != 2.8 || got.ExpectedHours != 56 || got.TargetPerWeek != 20 {
		t.Fatalf("reference must retain the existing WTD denominator: %+v", got)
	}
	// Book exactly the hypothetical schedule, without altering recorded vacation.
	for day := 2; day < 20; day++ {
		date := time.Date(2026, 11, day, 0, 0, 0, 0, time.UTC)
		if date.Weekday() == time.Saturday || date.Weekday() == time.Sunday || day == 3 || day == 5 || day == 18 {
			continue
		}
		hours := 8.0
		if day == 4 {
			hours = 4
		}
		d.Entries = append(d.Entries, models.Entry{Date: date.Format("2006-01-02"), ProjectID: "p", Hours: hours})
	}
	equal := buildWeekToDate(d, cal, now)
	if equal.RatePct != 150 || equal.RatePct != equal.ReferenceRatePct {
		t.Fatalf("8h schedule must produce exactly the reference WTD: %+v", equal)
	}
	d.Entries = append(d.Entries, models.Entry{Date: "2026-11-07", ProjectID: "p", Hours: 8})
	extra := buildWeekToDate(d, cal, now)
	if extra.ReferenceRatePct != 150 || extra.RatePct <= extra.ReferenceRatePct {
		t.Fatalf("extra bookings must change actual WTD only: %+v", extra)
	}
	for _, date := range []time.Time{
		time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC),
		time.Date(2027, 11, 1, 0, 0, 0, 0, time.UTC),
	} {
		if result := buildWeekToDate(d, cal, date); result.HasData {
			t.Errorf("%s: reference must be unavailable: %+v", date, result)
		}
	}
	d.FiscalYears[2027] = models.FiscalYearSettings{StandardTaskHours: 99999}
	if result := buildWeekToDate(d, cal, now); result.HasData {
		t.Fatalf("reference must be unavailable without a goal: %+v", result)
	}
}

func TestWeekToDateReferenceWithoutAvailableHours(t *testing.T) {
	d := models.Data{
		Settings: models.Settings{Year: 2026, FiscalYearStartMonth: 1},
		FiscalYears: map[int]models.FiscalYearSettings{
			2026: {WeekdayHours: 1000, HolidayDays: intPtr(0)},
		},
	}
	// January 1 is an elapsed weekday but a holiday, so the valid reference is zero.
	got := buildWeekToDate(d, holidays.New(2026, "SN"), time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	if !got.HasData || got.ReferenceHours != 0 || got.ReferenceRatePct != 0 {
		t.Fatalf("holiday-only period: %+v", got)
	}
	d.Projects = []models.Project{{ID: "vac", System: models.VacationSystem, FiscalYear: 2026}}
	d.Entries = []models.Entry{{Date: "2026-01-02", ProjectID: "vac", Hours: 8}}
	got = buildWeekToDate(d, holidays.New(2026, "SN"), time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC))
	if !got.HasData || got.ReferenceHours != 0 || got.ReferenceRatePct != 0 {
		t.Fatalf("holiday, vacation and weekend-only period: %+v", got)
	}
}

func TestWeekToDateReferenceCalendarBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name        string
		year, start int
		now         time.Time
		hours, rate float64
	}{
		{"leap-day", 2025, 2, time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC), 168, 200},
		{"year-change", 2027, 12, time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC), 184, 184},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := models.Data{
				Settings: models.Settings{Year: tc.year, FiscalYearStartMonth: tc.start},
				FiscalYears: map[int]models.FiscalYearSettings{
					tc.year: {WeekdayHours: float64(FYWeeks(tc.year, tc.start)) * 20, HolidayDays: intPtr(0)},
				},
			}
			got := buildWeekToDate(d, holidays.New(tc.year, "SN"), tc.now)
			if !got.HasData || got.ReferenceHours != tc.hours || got.ReferenceRatePct != tc.rate {
				t.Fatalf("got %+v, want %v hours and %v%% reference", got, tc.hours, tc.rate)
			}
		})
	}
}

// Without a fiscal-year goal there is no plan to compare against. The goal is
// derived, so "no goal" means the deductions eat the whole year.
func TestBuildWeekToDateWithoutGoal(t *testing.T) {
	now := time.Now().UTC()
	startMonth := int(now.AddDate(0, -5, 0).Month())
	year := FiscalYearOf(now, startMonth)
	d := models.Data{
		Settings:    models.Settings{Year: year, FederalState: "BY", WeeklyTargetHours: 40, FiscalYearStartMonth: startMonth},
		FiscalYears: map[int]models.FiscalYearSettings{year: {StandardTaskHours: 99999}},
	}
	if wtd := BuildWeekToDate(d, holidays.New(year, "BY")); wtd.HasData {
		t.Error("HasData = true without a FY goal, want false")
	}
}

// A fiscal year that does not contain today has nothing "to date".
func TestBuildWeekToDateOutsideFiscalYear(t *testing.T) {
	year := time.Now().UTC().Year() + 5
	d := models.Data{
		Settings: models.Settings{Year: year, FederalState: "BY", WeeklyTargetHours: 40, FiscalYearStartMonth: 7},
	}
	if wtd := BuildWeekToDate(d, holidays.New(year, "BY")); wtd.HasData {
		t.Errorf("HasData = true for FY %d, want false", year)
	}
}

func TestFiscalYearOf(t *testing.T) {
	cases := []struct {
		date       string
		startMonth int
		want       int
	}{
		{"2026-06-30", 7, 2026}, // last day of FY 2026
		{"2026-07-01", 7, 2027}, // first day of FY 2027
		{"2027-06-30", 7, 2027},
		{"2027-07-01", 7, 2028},
		{"2026-03-15", 1, 2026}, // start month January == calendar year
		{"2026-12-31", 1, 2026},
		{"2026-04-01", 4, 2027},
		{"2026-03-31", 4, 2026},
	}
	for _, c := range cases {
		tt, err := time.Parse("2006-01-02", c.date)
		if err != nil {
			t.Fatalf("parse %s: %v", c.date, err)
		}
		if got := FiscalYearOf(tt, c.startMonth); got != c.want {
			t.Errorf("FiscalYearOf(%s, startMonth %d) = %d, want %d", c.date, c.startMonth, got, c.want)
		}
	}
}

func TestBurndownEndsAtRemaining(t *testing.T) {
	d := sampleData()
	pts := BuildBurndown(d, "p1", "2026-01-01", "2026-12-31", 100)
	if len(pts) == 0 {
		t.Fatal("no burndown points")
	}
	last := pts[len(pts)-1]
	if last.Remaining != 88 {
		t.Errorf("final remaining = %v, want 88", last.Remaining)
	}
	if pts[0].Remaining != 100 {
		t.Errorf("start remaining = %v, want 100", pts[0].Remaining)
	}
}

func TestGoalSummaryTotals(t *testing.T) {
	d := models.Data{
		Settings: models.Settings{Year: 2026, FederalState: "BY", FiscalYearStartMonth: 1},
		// Gross 1000 h with nothing deducted -> the derived FY target is 1000 h.
		FiscalYears: map[int]models.FiscalYearSettings{
			2026: {WeekdayHours: 1000, HolidayDays: intPtr(0)},
		},
		Projects: []models.Project{
			{ID: "p1", AssignmentID: "1", Name: "Alpha", BudgetHours: 100, Active: true, FiscalYear: 2026},
		},
		Entries: []models.Entry{
			{Date: "2026-01-12", ProjectID: "p1", Hours: 8},
			{Date: "2026-12-21", ProjectID: "p1", Hours: 5},
			{Date: "2026-03-02", ProjectID: "p1", Hours: 3},
		},
	}
	cal := holidays.New(2026, "BY")
	gs := BuildGoalSummary(d, cal)

	if !gs.HasTarget || gs.TargetHours != 1000 {
		t.Fatalf("target = %v, want the net of the hour configuration (1000)", gs.TargetHours)
	}
	// All hours count towards the projection regardless of past/future.
	if gs.Projected != 16 {
		t.Errorf("projected = %v, want 16 (8+5+3)", gs.Projected)
	}
	// Booked (past) + forecast (today/future) must add up to the projection.
	if round1(gs.ActualTotal+gs.ForecastRemaining) != gs.Projected {
		t.Errorf("actual %v + forecast %v != projected %v", gs.ActualTotal, gs.ForecastRemaining, gs.Projected)
	}
	if gs.WorkingDaysYear < 240 || gs.WorkingDaysYear > 255 {
		t.Errorf("working days = %d, out of expected 240-255 range", gs.WorkingDaysYear)
	}
	var qsum float64
	for _, q := range gs.Quarters {
		qsum += q.Target
	}
	if qsum < 995 || qsum > 1005 {
		t.Errorf("sum of quarter targets = %v, want ~1000", qsum)
	}
	if len(gs.Months) != 12 {
		t.Errorf("months = %d, want 12", len(gs.Months))
	}
}

func TestFYCapacityBreakdownAndOverride(t *testing.T) {
	d := models.Data{
		Settings: models.Settings{Year: 2026, FederalState: "BY", FiscalYearStartMonth: 1},
		FiscalYears: map[int]models.FiscalYearSettings{
			2026: {VacationDays: 30, StandardTaskHours: 250},
		},
	}
	cal := holidays.New(2026, "BY")

	c := BuildFYCapacity(d, cal, 2026)
	if c.HoursOverridden || c.HolidayOverridden {
		t.Error("no override configured, must report the calendar values")
	}
	if c.WeekdayHours != c.WeekdayHoursAuto || c.WeekdayHours != round1(float64(c.WeekdayDays)*8) {
		t.Errorf("gross hours = %v, want %d weekdays * 8h", c.WeekdayHours, c.WeekdayDays)
	}
	if c.VacationHours != 240 {
		t.Errorf("vacation hours = %v, want 240", c.VacationHours)
	}
	if c.HolidayDays == 0 || c.HolidayDays != c.HolidayDaysAuto || c.HolidayHours != round1(float64(c.HolidayDays)*8) {
		t.Errorf("holiday hours = %v for %d days", c.HolidayHours, c.HolidayDays)
	}
	want := round1(c.WeekdayHours - c.VacationHours - c.HolidayHours - 250)
	if c.RemainingHours != want {
		t.Errorf("remaining = %v, want %v", c.RemainingHours, want)
	}

	// Manual gross hours and holidays win over the calendar, and the net is the
	// FY target.
	fy := d.FiscalYears[2026]
	fy.WeekdayHours = 1800
	fy.HolidayDays = intPtr(3)
	d.FiscalYears[2026] = fy
	c = BuildFYCapacity(d, cal, 2026)
	if !c.HoursOverridden || c.WeekdayHours != 1800 {
		t.Errorf("gross override ignored: %+v", c)
	}
	if !c.HolidayOverridden || c.HolidayDays != 3 || c.HolidayHours != 24 {
		t.Errorf("holiday override ignored: %+v", c)
	}
	gs := BuildGoalSummary(d, cal)
	if gs.WeekdayHours != 1800 || gs.WeekdayHoursAuto != c.WeekdayHoursAuto {
		t.Errorf("goal gross hours = %v (auto %v), want 1800", gs.WeekdayHours, gs.WeekdayHoursAuto)
	}
	if want := round1(1800 - 24 - 240 - 250); gs.AvailableHours != want || gs.TargetHours != want {
		t.Errorf("available %v / target %v, want %v", gs.AvailableHours, gs.TargetHours, want)
	}
}

func TestGoalHolidaysExcludedAndCapacity(t *testing.T) {
	d := models.Data{
		Settings: models.Settings{
			Year: 2026, FederalState: "BY", FiscalYearStartMonth: 1, AnnualVacationDays: 10,
		},
		Entries: []models.Entry{
			// One booking in the past, one in the future.
			{Date: "2026-01-12", ProjectID: "p1", Hours: 8},
			{Date: "2026-12-21", ProjectID: "p1", Hours: 5},
		},
	}
	cal := holidays.New(2026, "BY")
	gs := BuildGoalSummary(d, cal)

	// Holidays exist but must NOT contribute to the projection.
	if gs.HolidayHours <= 0 {
		t.Fatalf("expected some holiday hours, got %v", gs.HolidayHours)
	}
	wantProjected := round1(gs.ActualTotal + gs.ForecastRemaining)
	if gs.Projected != wantProjected {
		t.Errorf("projected = %v, want %v (actual + forecast remaining, no holidays)", gs.Projected, wantProjected)
	}

	// Capacity: gross weekday hours, vacation deduction, and the net is the goal.
	if gs.WeekdayHours != round1(float64(gs.WeekdayDays)*8) {
		t.Errorf("weekday hours = %v, want %v", gs.WeekdayHours, float64(gs.WeekdayDays)*8)
	}
	if gs.VacationHours != 80 {
		t.Errorf("vacation hours = %v, want 80", gs.VacationHours)
	}
	wantAvail := round1(gs.WeekdayHours - gs.HolidayHours - gs.VacationHours)
	if gs.AvailableHours != wantAvail || gs.TargetHours != wantAvail {
		t.Errorf("available %v / target %v, want %v", gs.AvailableHours, gs.TargetHours, wantAvail)
	}
	if gs.PctOfWeekdays != round1(gs.TargetHours/gs.WeekdayHours*100) {
		t.Errorf("pct of weekdays = %v", gs.PctOfWeekdays)
	}

	// Pace: remaining goal divided by remaining working days.
	if gs.RemainingGoal != round1(gs.TargetHours-gs.ActualTotal) {
		t.Errorf("remaining goal = %v, want %v", gs.RemainingGoal, gs.TargetHours-gs.ActualTotal)
	}
	if gs.RemainingWorkdays != gs.WorkingDaysYear-gs.WorkingDaysDone {
		t.Errorf("remaining workdays = %d, mismatch", gs.RemainingWorkdays)
	}
	if gs.RemainingWorkdays > 0 {
		want := round1(gs.RemainingGoal / float64(gs.RemainingWorkdays))
		if gs.RequiredPerDay != want {
			t.Errorf("required per day = %v, want %v", gs.RequiredPerDay, want)
		}
	}
}

func TestForecastActualSplitByDate(t *testing.T) {
	// Hours are classified as booked or forecast purely by date: days before
	// today are booked ("Actual"), today and later are forecast. Each case books
	// 8 h 14 days before today and 5 h 14 days after it. Around New Year one of
	// them belongs to the neighbouring fiscal year (start month January).
	cases := []struct {
		today                               string
		actual, forecast, carryOver, future float64
		remaining                           float64
	}{
		{today: "2026-07-15", actual: 8, forecast: 5, remaining: 87},
		{today: "2026-12-17", actual: 8, forecast: 5, remaining: 87},
		{today: "2026-12-18", actual: 8, future: 5, remaining: 92},
		{today: "2026-12-30", actual: 8, future: 5, remaining: 92},
		{today: "2026-12-31", actual: 8, future: 5, remaining: 92},
		{today: "2027-01-01", forecast: 5, carryOver: 8, remaining: 87},
		{today: "2027-01-14", forecast: 5, carryOver: 8, remaining: 87},
		{today: "2027-01-15", actual: 8, forecast: 5, remaining: 87},
	}
	for _, c := range cases {
		t.Run(c.today, func(t *testing.T) {
			today, err := time.Parse("2006-01-02", c.today)
			if err != nil {
				t.Fatal(err)
			}
			year := today.Year()
			d := models.Data{
				Settings: models.Settings{Year: year, FederalState: "BY", WeeklyTargetHours: 40, FiscalYearStartMonth: 1},
				Projects: []models.Project{{ID: "p1", Name: "Alpha", BudgetHours: 100, Active: true, FiscalYear: year}},
				Entries: []models.Entry{
					{Date: today.AddDate(0, 0, -14).Format("2006-01-02"), ProjectID: "p1", Hours: 8},
					{Date: today.AddDate(0, 0, 14).Format("2006-01-02"), ProjectID: "p1", Hours: 5},
				},
			}
			ys := buildYearSummary(d, holidays.New(year, "BY"), today)
			if len(ys.Projects) != 1 {
				t.Fatalf("projects = %d, want 1", len(ys.Projects))
			}
			alpha := ys.Projects[0]
			if alpha.Actual != c.actual {
				t.Errorf("alpha actual (past) = %v, want %v", alpha.Actual, c.actual)
			}
			if alpha.Forecast != c.forecast {
				t.Errorf("alpha forecast (future) = %v, want %v", alpha.Forecast, c.forecast)
			}
			if want := c.actual + c.forecast; alpha.Consumed != want {
				t.Errorf("alpha consumed (this FY) = %v, want %v", alpha.Consumed, want)
			}
			if alpha.CarryOver != c.carryOver {
				t.Errorf("alpha carry-over (earlier FY) = %v, want %v", alpha.CarryOver, c.carryOver)
			}
			if alpha.FutureFY != c.future {
				t.Errorf("alpha future FY = %v, want %v", alpha.FutureFY, c.future)
			}
			if alpha.Remaining != c.remaining {
				t.Errorf("alpha remaining = %v, want %v", alpha.Remaining, c.remaining)
			}
		})
	}
}

func TestFiscalYearBoundaries(t *testing.T) {
	// FY is named after the calendar year in which it ENDS.
	cases := []struct {
		name             string
		year, startMonth int
		wantStart        string
		wantEnd          string
	}{
		// July start: FY 2027 runs 01.07.2026–30.06.2027.
		{"july-fy27", 2027, 7, "2026-07-01", "2027-06-30"},
		{"july-fy26", 2026, 7, "2025-07-01", "2026-06-30"},
		// January start equals the calendar year (no shift).
		{"jan-fy27", 2027, 1, "2027-01-01", "2027-12-31"},
		// April start: FY 2027 runs 01.04.2026–31.03.2027.
		{"april-fy27", 2027, 4, "2026-04-01", "2027-03-31"},
	}
	for _, c := range cases {
		start, end := FiscalYear(c.year, c.startMonth)
		if got := start.Format("2006-01-02"); got != c.wantStart {
			t.Errorf("%s: start = %s, want %s", c.name, got, c.wantStart)
		}
		if got := end.Format("2006-01-02"); got != c.wantEnd {
			t.Errorf("%s: end = %s, want %s", c.name, got, c.wantEnd)
		}
	}
}

func TestProjectBookable(t *testing.T) {
	p := models.Project{StartDate: "2026-03-01", EndDate: "2026-03-31"}
	cases := []struct {
		date string
		want bool
	}{
		{"2026-02-28", false},
		{"2026-03-01", true}, // inclusive start
		{"2026-03-15", true},
		{"2026-03-31", true}, // inclusive end
		{"2026-04-01", false},
	}
	for _, c := range cases {
		if got := p.Bookable(c.date); got != c.want {
			t.Errorf("Bookable(%s) = %v, want %v", c.date, got, c.want)
		}
	}
	// Open window: everything is bookable.
	open := models.Project{}
	if !open.Bookable("2026-01-01") || !open.Bookable("2026-12-31") {
		t.Errorf("open window must accept any date")
	}
}

func TestProjectWindowBurnrate(t *testing.T) {
	d := sampleData()
	d.Projects = []models.Project{
		{ID: "p1", Name: "Alpha", BudgetHours: 100, Active: true, FiscalYear: 2026,
			StartDate: "2026-03-02", EndDate: "2026-03-06"}, // a full Mon-Fri week, no BY holidays
	}
	d.Entries = []models.Entry{
		{Date: "2026-03-03", ProjectID: "p1", Hours: 5}, // inside window
		{Date: "2026-03-10", ProjectID: "p1", Hours: 7}, // outside window
	}
	ys := BuildYearSummary(d, holidays.New(2026, "BY"))
	var p ProjectSummary
	for _, ps := range ys.Projects {
		if ps.Project.ID == "p1" {
			p = ps
		}
	}
	if !p.HasCustomWindow {
		t.Errorf("HasCustomWindow = false, want true")
	}
	if p.StartDate != "2026-03-02" || p.EndDate != "2026-03-06" {
		t.Errorf("window = %s..%s, want 2026-03-02..2026-03-06", p.StartDate, p.EndDate)
	}
	if p.WindowWorkdays != 5 {
		t.Errorf("WindowWorkdays = %d, want 5", p.WindowWorkdays)
	}
	if p.BurnPerWorkday != 20 { // 100 / 5
		t.Errorf("BurnPerWorkday = %v, want 20", p.BurnPerWorkday)
	}
	if p.BurnPerWeek != 100 { // 100 / (5/5)
		t.Errorf("BurnPerWeek = %v, want 100", p.BurnPerWeek)
	}
	if p.OutOfWindow != 7 {
		t.Errorf("OutOfWindow = %v, want 7", p.OutOfWindow)
	}
}

// vacationData has one real project and one auto-managed vacation project in
// week 3 of 2026 (Mon 2026-01-12 .. Fri 2026-01-16). The hour configuration is
// set so the derived FY target is exactly 1000 h.
func vacationData() models.Data {
	return models.Data{
		Settings: models.Settings{
			Year: 2026, FederalState: "BY", WeeklyTargetHours: 40,
			FiscalYearStartMonth: 1,
		},
		FiscalYears: map[int]models.FiscalYearSettings{
			2026: {WeekdayHours: 1000, HolidayDays: intPtr(0)},
		},
		Projects: []models.Project{
			{ID: "p1", Name: "Alpha", BudgetHours: 100, Active: true, FiscalYear: 2026},
			{ID: "vacation-2026", Name: "Urlaub", BudgetHours: 240, Active: true, FiscalYear: 2026, System: models.VacationSystem},
		},
		Entries: []models.Entry{
			{Date: "2026-01-12", ProjectID: "p1", Hours: 8},
			{Date: "2026-01-13", ProjectID: "vacation-2026", Hours: 8},
			{Date: "2026-01-14", ProjectID: "vacation-2026", Hours: 8},
		},
	}
}

func TestVacationCountsTowardsUtilization(t *testing.T) {
	d := vacationData()
	wv := BuildYearSummary(d, holidays.New(2026, "BY")).WeekTotals[2]

	// Vacation consumes available working time, so it counts towards the
	// utilization/status basis.
	if wv.Hours != 24 {
		t.Errorf("week total = %v, want 24 (vacation included)", wv.Hours)
	}
	if wv.Status.Key != "min" {
		t.Errorf("status = %q, want min (24h <= 26h minimum)", wv.Status.Key)
	}
}

func TestVacationExcludedFromGoalOnly(t *testing.T) {
	d := vacationData()
	cal := holidays.New(2026, "BY")
	ys := BuildYearSummary(d, cal)

	// Vacation still appears as a project with its own consumption/budget.
	var vac ProjectSummary
	found := false
	for _, p := range ys.Projects {
		if p.Project.ID == "vacation-2026" {
			vac, found = p, true
		}
	}
	if !found {
		t.Fatal("vacation project missing from year summary")
	}
	if vac.Consumed != 16 { // 8 + 8, both days count
		t.Errorf("vacation consumed = %v, want 16", vac.Consumed)
	}
	// Weekly totals (the Ampel) include vacation: week 3 = 8h p1 + 16h vacation.
	var w3 WeekTotal
	for _, wt := range ys.WeekTotals {
		if wt.Week == 3 {
			w3 = wt
		}
	}
	if w3.Hours != 24 {
		t.Errorf("week 3 hours = %v, want 24 (vacation included)", w3.Hours)
	}

	// The FY goal still excludes vacation entirely.
	gs := BuildGoalSummary(d, cal)
	if gs.ActualTotal != 8 {
		t.Errorf("goal actual total = %v, want 8 (vacation excluded)", gs.ActualTotal)
	}
	if gs.ForecastRemaining != 0 {
		t.Errorf("goal forecast remaining = %v, want 0 (vacation excluded, no future work)", gs.ForecastRemaining)
	}
}

func TestGoalHalves(t *testing.T) {
	d := vacationData()
	gs := BuildGoalSummary(d, holidays.New(2026, "BY"))
	if len(gs.Halves) != 2 {
		t.Fatalf("halves = %d, want 2", len(gs.Halves))
	}
	if gs.Halves[0].Target != 500 || gs.Halves[1].Target != 500 {
		t.Errorf("half targets = %v/%v, want 500/500", gs.Halves[0].Target, gs.Halves[1].Target)
	}
	// Half projections sum to the overall projection (both derive from months).
	if round1(gs.Halves[0].Projected+gs.Halves[1].Projected) != gs.Projected {
		t.Errorf("halves projected sum = %v, want %v", gs.Halves[0].Projected+gs.Halves[1].Projected, gs.Projected)
	}
	if gs.Halves[0].Label == "" || gs.Halves[1].Label == "" {
		t.Error("half labels must not be empty")
	}
}

func TestBuildGoalFlowRollsUpEveryStage(t *testing.T) {
	d := vacationData() // FY 2026 = calendar year, 8h on p1 in January, 16h vacation
	d.Projects = append(d.Projects, models.Project{ID: "p2", Name: "Beta", BudgetHours: 50, Active: true, FiscalYear: 2026})
	d.Entries = append(d.Entries,
		models.Entry{Date: "2026-01-20", ProjectID: "p2", Hours: 4},
		models.Entry{Date: "2026-05-11", ProjectID: "p2", Hours: 6},
		models.Entry{Date: "2026-09-14", ProjectID: "p1", Hours: 2},
		models.Entry{Date: "2025-12-15", ProjectID: "p1", Hours: 9}, // outside the FY
	)
	f := BuildGoalFlow(d, holidays.New(2026, "BY"))

	if !f.HasData {
		t.Fatal("flow must carry data")
	}
	// 8 + 4 + 6 + 2; vacation and the pre-FY day are excluded.
	if f.Total != 20 {
		t.Errorf("total = %v, want 20", f.Total)
	}
	if len(f.Stages) != 5 {
		t.Fatalf("stages = %d, want 5", len(f.Stages))
	}
	// Every stage is a pure roll-up, so all of them carry the same sum.
	for si, st := range f.Stages {
		sum := 0.0
		for _, n := range st {
			sum += n.Hours
		}
		if round1(sum) != f.Total {
			t.Errorf("stage %d sums to %v, want %v", si, sum, f.Total)
		}
	}
	if len(f.Stages[0]) != 2 {
		t.Errorf("projects = %d, want 2 (vacation excluded)", len(f.Stages[0]))
	}
	// Only months carrying hours become nodes: Jan, Mai, Sep.
	if len(f.Stages[1]) != 3 {
		t.Errorf("months = %d, want 3", len(f.Stages[1]))
	}
	if len(f.Stages[4]) != 1 || f.Stages[4][0].Hours != 20 {
		t.Fatalf("year node = %+v, want a single node with 20 h", f.Stages[4])
	}
	// Links of every stage add up to the total as well.
	perStage := map[int]float64{}
	for _, l := range f.Links {
		perStage[l.Stage] += l.Hours
	}
	for stage := 0; stage < 4; stage++ {
		if round1(perStage[stage]) != f.Total {
			t.Errorf("links of stage %d sum to %v, want %v", stage, perStage[stage], f.Total)
		}
	}
	// The booked share is a roll-up too, and never exceeds the planned hours.
	if f.Booked > f.Total {
		t.Errorf("booked = %v, must not exceed total %v", f.Booked, f.Total)
	}
	for si, st := range f.Stages {
		sum := 0.0
		for _, n := range st {
			if n.Booked > n.Hours {
				t.Errorf("stage %d node %q: booked %v > planned %v", si, n.ID, n.Booked, n.Hours)
			}
			sum += n.Booked
		}
		if round1(sum) != f.Booked {
			t.Errorf("stage %d booked sums to %v, want %v", si, sum, f.Booked)
		}
	}
	// Period targets are the evenly split fiscal-year goal (1000 h here).
	wantTarget := map[int]float64{1: round1(1000.0 / 12), 2: 250, 3: 500, 4: 1000}
	for stage, want := range wantTarget {
		for _, n := range f.Stages[stage] {
			if n.Target != want {
				t.Errorf("stage %d node %q: target %v, want %v", stage, n.ID, n.Target, want)
			}
			if n.StateLabel == "" {
				t.Errorf("stage %d node %q: missing state label", stage, n.ID)
			}
		}
	}
	// Projects have no goal of their own.
	for _, n := range f.Stages[0] {
		if n.Target != 0 || n.StateLabel != "" {
			t.Errorf("project node %q must not carry a target/state: %+v", n.ID, n)
		}
	}
}

func TestFYMonthsDone(t *testing.T) {
	now := time.Now().UTC()
	if got := FYMonthsDone(now.Year()+5, 1); got != 0 {
		t.Errorf("future fiscal year = %d months done, want 0", got)
	}
	if got := FYMonthsDone(now.Year()-5, 1); got != 12 {
		t.Errorf("past fiscal year = %d months done, want 12", got)
	}
	if got := FYMonthsDone(now.Year(), 1); got != int(now.Month())-1 {
		t.Errorf("current calendar year = %d months done, want %d", got, int(now.Month())-1)
	}
}

func TestFYMonthProgress(t *testing.T) {
	now := time.Now().UTC()
	if got := FYMonthProgress(now.Year()+5, 1); got != 0 {
		t.Errorf("future fiscal year = %v, want 0", got)
	}
	if got := FYMonthProgress(now.Year()-5, 1); got != 12 {
		t.Errorf("past fiscal year = %v, want 12", got)
	}
	// Progress uses whole UTC days, so the first day is exactly the lower
	// month boundary.
	got := FYMonthProgress(now.Year(), 1)
	daysInMonth := time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	want := float64(now.Month()-1) + float64(now.Day()-1)/float64(daysInMonth)
	if got != want {
		t.Errorf("progress = %v, want %v", got, want)
	}
}

func TestBuildGoalFlowWithoutHours(t *testing.T) {
	d := vacationData()
	d.Entries = nil
	if f := BuildGoalFlow(d, holidays.New(2026, "BY")); f.HasData || f.Total != 0 || len(f.Links) != 0 {
		t.Errorf("empty flow expected, got %+v", f)
	}
}

func TestSankeySpanWeeks(t *testing.T) {
	maxW := FYWeeks(2026, 1)
	cases := []struct {
		key   string
		weeks int
	}{
		{"1w", 1},
		{"2w", 2},
		{"4w", 4},
		{"2m", 8},
		{"3m", 13},
		{"fy", maxW},
	}
	for _, c := range cases {
		if _, weeks := sankeySpan(2026, 1, 10, c.key); weeks != c.weeks {
			t.Errorf("%s: weeks=%d, want %d", c.key, weeks, c.weeks)
		}
	}
	// An unknown key falls back to the default range.
	if NormalizeSankeyRange("bogus") != SankeyDefaultRange {
		t.Errorf("unknown range not normalised to default")
	}
}

func TestBuildSankeyIncludesVacationAsBand(t *testing.T) {
	d := vacationData() // FY 2026 (calendar year), all entries in January
	sk := BuildSankey(d, holidays.New(2026, "BY"), "fy", 0)

	// Vacation is an ordinary band: 8h on p1 plus 16h of vacation.
	if sk.Total != 24 {
		t.Errorf("total = %v, want 24 (vacation is part of the bands)", sk.Total)
	}
	if sk.ProjectTotals["vacation-2026"] != 16 {
		t.Errorf("vacation total = %v, want 16", sk.ProjectTotals["vacation-2026"])
	}
	if sk.ProjectTotals["p1"] != 8 {
		t.Errorf("p1 total = %v, want 8", sk.ProjectTotals["p1"])
	}
	// Stack order is by total desc, so vacation (16h) comes before p1 (8h).
	if len(sk.Projects) != 2 || sk.Projects[0].ID != "vacation-2026" || sk.Projects[1].ID != "p1" {
		t.Fatalf("projects = %+v, want vacation before p1", sk.Projects)
	}
	// Every range is bucketed by week, so a whole FY yields one column per week.
	if want := FYWeeks(2026, 1); len(sk.Buckets) != want {
		t.Errorf("fy buckets = %d, want %d weeks", len(sk.Buckets), want)
	}
	var hit *SankeyBucket
	for i := range sk.Buckets {
		if sk.Buckets[i].Total > 0 {
			if hit != nil {
				t.Fatal("hours must land in a single week")
			}
			hit = &sk.Buckets[i]
		}
	}
	if hit == nil || hit.Total != 24 {
		t.Fatalf("week with hours = %+v, want total 24", hit)
	}
	if sk.MaxBucket != 24 {
		t.Errorf("max bucket = %v, want 24", sk.MaxBucket)
	}
	if hit.Hours["vacation-2026"] != 16 {
		t.Errorf("vacation band = %v, want 16", hit.Hours["vacation-2026"])
	}
	// Free time = weekdays*8 - holidays - planned hours (vacation included).
	wantFree := hit.WeekdayHours - hit.HolidayHours - hit.Total
	if hit.FreeHours != round1(wantFree) {
		t.Errorf("free = %v, want %v", hit.FreeHours, round1(wantFree))
	}
	if hit.WeekdayHours == 0 {
		t.Error("weekday hours must be counted for the capacity")
	}
	// A whole-FY span cannot be shifted any further.
	if sk.CanPrev || sk.CanNext {
		t.Error("fy span must not offer prev/next navigation")
	}
}

func TestShiftSankeySpan(t *testing.T) {
	const maxW = 52
	cases := []struct {
		name                      string
		base, weeks, offset       int
		wantStart, wantAppliedOff int
	}{
		{"no shift", 20, 4, 0, 20, 0},
		{"one span back", 20, 4, -1, 16, -1},
		{"two spans forward", 20, 4, 2, 28, 2},
		{"clamped at fy start", 3, 4, -5, 1, -1},
		{"clamped at fy end", 48, 4, 3, 49, 1},
		{"whole fy cannot move", 1, maxW, -2, 1, 0},
	}
	for _, c := range cases {
		start, applied := shiftSankeySpan(c.base, c.weeks, maxW, c.offset)
		if start != c.wantStart || applied != c.wantAppliedOff {
			t.Errorf("%s: start=%d offset=%d, want start=%d offset=%d", c.name, start, applied, c.wantStart, c.wantAppliedOff)
		}
		if start < 1 || start+c.weeks-1 > maxW {
			t.Errorf("%s: span %d..%d leaves the fiscal year", c.name, start, start+c.weeks-1)
		}
	}
}

func TestBuildSankeyOffsetShiftsIntoThePast(t *testing.T) {
	d := vacationData()
	cal := holidays.New(2026, "BY")
	cur := BuildSankey(d, cal, "4w", 0)
	prev := BuildSankey(d, cal, "4w", -1)

	if !cur.CanPrev {
		t.Fatal("a 4-week span inside the FY must allow stepping back")
	}
	if prev.Offset != -1 {
		t.Errorf("offset = %d, want -1", prev.Offset)
	}
	if len(prev.Buckets) != len(cur.Buckets) {
		t.Errorf("buckets = %d, want %d (same span length)", len(prev.Buckets), len(cur.Buckets))
	}
	if prev.RangeLabel == cur.RangeLabel {
		t.Errorf("shifted span must cover a different range (got %q twice)", prev.RangeLabel)
	}
	if prev.PrevOffset != -2 || prev.NextOffset != 0 {
		t.Errorf("navigation offsets = %d/%d, want -2/0", prev.PrevOffset, prev.NextOffset)
	}
}

// An inactive project is finished: hours already booked or forecast stay
// untouched, but the budget nobody ever planned is released and stops counting
// towards the available budget, the remainder and the required pace. The fiscal
// year is in the past so every hour counts as booked, independent of today.
func TestInactiveProjectReleasesUnplannedBudget(t *testing.T) {
	d := models.Data{
		Settings: models.Settings{Year: 2020, FederalState: "BY", WeeklyTargetHours: 40, FiscalYearStartMonth: 1},
		Projects: []models.Project{
			{ID: "done", AssignmentID: "A-1", Name: "Abgeschlossen", BudgetHours: 100, Active: false, FiscalYear: 2020},
			{ID: "open", AssignmentID: "A-2", Name: "Laufend", BudgetHours: 100, Active: true, FiscalYear: 2020},
			{ID: "over", AssignmentID: "A-3", Name: "Überbucht", BudgetHours: 10, Active: false, FiscalYear: 2020},
		},
		Entries: []models.Entry{
			{Date: "2020-01-13", ProjectID: "done", Hours: 30},
			{Date: "2020-01-14", ProjectID: "open", Hours: 20},
			{Date: "2020-01-15", ProjectID: "over", Hours: 25},
		},
	}
	cal := holidays.New(2020, "BY")
	ys := BuildYearSummary(d, cal)
	byID := map[string]ProjectSummary{}
	for _, ps := range ys.Projects {
		byID[ps.Project.ID] = ps
	}

	done := byID["done"]
	if done.Released != 70 || done.AvailableBudget != 30 {
		t.Errorf("inactive Released/AvailableBudget = %v/%v, want 70/30", done.Released, done.AvailableBudget)
	}
	if done.Remaining != 0 {
		t.Errorf("inactive Remaining = %v, want 0", done.Remaining)
	}
	if done.Consumed != 30 {
		t.Errorf("inactive Consumed = %v, want 30 (booked hours are kept)", done.Consumed)
	}
	if done.PlannedPct != 100 {
		t.Errorf("inactive PlannedPct = %v, want 100", done.PlannedPct)
	}
	if done.RequiredPerWorkday != 0 {
		t.Errorf("inactive RequiredPerWorkday = %v, want 0", done.RequiredPerWorkday)
	}

	if open := byID["open"]; open.Released != 0 || open.Remaining != 80 {
		t.Errorf("active Released/Remaining = %v/%v, want 0/80", open.Released, open.Remaining)
	}
	// Nothing is released when more was booked than budgeted.
	if over := byID["over"]; over.Released != 0 || over.Remaining != -15 {
		t.Errorf("over-booked Released/Remaining = %v/%v, want 0/-15", over.Released, over.Remaining)
	}

	if !ys.HasReleased || ys.TotalReleased != 70 {
		t.Errorf("HasReleased/TotalReleased = %v/%v, want true/70", ys.HasReleased, ys.TotalReleased)
	}
	if ys.TotalBudget != 210 || ys.TotalAvailable != 140 || ys.TotalRemaining != 65 {
		t.Errorf("totals budget/available/remaining = %v/%v/%v, want 210/140/65",
			ys.TotalBudget, ys.TotalAvailable, ys.TotalRemaining)
	}
	if ys.TotalHours != 75 {
		t.Errorf("TotalHours = %v, want 75 (booked hours are kept)", ys.TotalHours)
	}

	// Reactivating hands the whole budget back.
	d.Projects[0].Active = true
	ys = BuildYearSummary(d, cal)
	for _, ps := range ys.Projects {
		if ps.Project.ID == "done" && (ps.Released != 0 || ps.Remaining != 70) {
			t.Errorf("reactivated Released/Remaining = %v/%v, want 0/70", ps.Released, ps.Remaining)
		}
	}
	if ys.HasReleased {
		t.Error("HasReleased = true although no active project releases budget")
	}
}

// The weekly utilization tables run from week 1 up to the last week that has
// hours, so unplanned gaps stay visible. Hours outside the fiscal year never
// extend that bound — the list always ends at the fiscal-year change.
func TestLastPlannedWeek(t *testing.T) {
	cal := holidays.New(2026, "BY")
	d := sampleData() // FY 2026 == calendar year, hours in week 3

	if got := BuildYearSummary(d, cal).LastPlannedWeek; got != 3 {
		t.Errorf("LastPlannedWeek = %d, want 3", got)
	}

	d.Entries = append(d.Entries, models.Entry{Date: "2027-02-01", ProjectID: "p1", Hours: 8})
	if got := BuildYearSummary(d, cal).LastPlannedWeek; got != 3 {
		t.Errorf("LastPlannedWeek = %d after booking into the next fiscal year, want 3", got)
	}

	d.Entries = append(d.Entries, models.Entry{Date: "2026-12-30", ProjectID: "p1", Hours: 8})
	ys := BuildYearSummary(d, cal)
	if want := FYWeeks(2026, 1); ys.LastPlannedWeek != want {
		t.Errorf("LastPlannedWeek = %d, want %d (last week of the fiscal year)", ys.LastPlannedWeek, want)
	}
	if ys.LastPlannedWeek > len(ys.WeekTotals) {
		t.Errorf("LastPlannedWeek = %d exceeds the %d listed weeks", ys.LastPlannedWeek, len(ys.WeekTotals))
	}

	d.Entries = nil
	if got := BuildYearSummary(d, cal).LastPlannedWeek; got != 0 {
		t.Errorf("LastPlannedWeek = %d without any hours, want 0", got)
	}
}
