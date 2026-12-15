package web

import (
	"fmt"
	"github.com/daknoblo/forecast-tool/internal/i18n"
	"html/template"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/daknoblo/forecast-tool/internal/forecast"
	"github.com/daknoblo/forecast-tool/internal/models"
)

// sanitizeColor returns a safe hex colour for direct inclusion in SVG markup,
// falling back to the default accent when the input is not a valid #RGB/#RRGGBB
// value. Because the generated SVG is emitted as template.HTML (bypassing the
// auto-escaping of html/template), untrusted colour strings could otherwise
// break out of the attribute and inject markup.
func sanitizeColor(c string) string {
	c = strings.TrimSpace(c)
	if !models.IsHexColor(c) {
		return "#2563eb"
	}
	return c
}

// burndownSVG renders a simple, dependency-free burn-down chart as inline SVG.
// The X axis is the calendar week (with month labels), the Y axis is the
// remaining budget in hours.
func burndownSVG(points []forecast.BurnPoint, budget float64, color string, languages ...string) template.HTML {
	tr := i18n.Translator(languages...)
	const (
		w    = 720.0
		h    = 256.0
		padL = 44.0
		padR = 16.0
		padT = 16.0
		padB = 44.0
	)
	color = sanitizeColor(color)
	plotW := w - padL - padR
	plotH := h - padT - padB

	n := len(points)
	if n < 2 {
		// Not enough data to draw a meaningful curve; numeric-only placeholder.
		return template.HTML(fmt.Sprintf( // #nosec G203 -- constant SVG shell, numeric values only
			tr(`<svg viewBox="0 0 %g %g" class="burndown" role="img" aria-label="Burn-Down"></svg>`), w, h))
	}
	yMax := budget
	if yMax <= 0 {
		yMax = 1
	}

	x := func(i int) float64 { return padL + plotW*float64(i)/float64(n-1) }
	y := func(val float64) float64 {
		v := val
		if v < 0 {
			v = 0
		}
		return padT + plotH*(1-v/yMax)
	}

	var b strings.Builder
	fmt.Fprintf(&b, tr(`<svg viewBox="0 0 %g %g" class="burndown" role="img" aria-label="Burn-Down">`), w, h)

	// axes
	fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="#cbd5e1"/>`, padL, padT, padL, padT+plotH)
	fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="#cbd5e1"/>`, padL, padT+plotH, padL+plotW, padT+plotH)

	// y gridlines / labels (0, 50%, 100% of budget)
	for _, frac := range []float64{0, 0.5, 1} {
		val := budget * frac
		yy := y(val)
		fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="#eef2f7"/>`, padL, yy, padL+plotW, yy)
		fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="10" fill="#64748b" text-anchor="end">%s</text>`), padL-6, yy+3, chartHours(round1(val)))
	}

	// Center month captions within their visible spans, not on the boundary.
	for start := 0; start < n; {
		end := start + 1
		for end < n && points[end].Month == points[start].Month {
			end++
		}
		left, right := x(start), x(n-1)
		if end < n {
			right = x(end)
		}
		p := points[start]
		label := tr(monthAbbrev(p.Month))
		if p.Month == 1 {
			label = fmt.Sprintf("%s '%02d", label, p.Year%100)
		}
		fmt.Fprintf(&b, `<line class="burn-month-boundary" x1="%g" y1="%g" x2="%g" y2="%g" stroke="#b8cbd9"/>`, left, padT, left, padT+plotH)
		fmt.Fprintf(&b, `<text class="burn-month-label" x="%g" y="%g" font-size="10" font-weight="600" fill="#475569" text-anchor="middle">%s</text>`,
			(left+right)/2, padT+plotH+30, label)
		start = end
	}

	// ideal line (full budget at the start -> 0 at the end)
	fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="#94a3b8" stroke-dasharray="4 4"/>`,
		x(0), y(budget), x(n-1), y(0))

	// actual remaining polyline
	var pts strings.Builder
	for i, p := range points {
		fmt.Fprintf(&pts, "%g,%g ", x(i), y(p.Remaining))
	}
	fmt.Fprintf(&b, `<polyline fill="none" stroke="%s" stroke-width="2" points="%s"/>`, color, strings.TrimSpace(pts.String()))

	// Keep labels at least 41 SVG units apart; full-year windows use four weeks.
	step := int(math.Ceil(float64(n-1) / 16))
	if step < 1 {
		step = 1
	}
	for i, p := range points {
		xx := x(i)
		fmt.Fprintf(&b, `<line class="burn-week-tick" x1="%g" y1="%g" x2="%g" y2="%g" stroke="#cbd5e1"/>`,
			xx, padT+plotH, xx, padT+plotH+4)
		if (i%step == 0 && n-1-i >= step) || i == n-1 {
			fmt.Fprintf(&b, tr(`<text class="burn-week-label" x="%g" y="%g" font-size="10" fill="#64748b" text-anchor="middle">KW%02d</text>`),
				xx, padT+plotH+15, p.ISOWeek)
		}
	}

	// Full-height hit areas make each weekly value discoverable without dot clutter.
	for i, p := range points {
		left, right := x(i)-plotW/float64(n-1)/2, x(i)+plotW/float64(n-1)/2
		left, right = math.Max(padL, left), math.Min(padL+plotW, right)
		title := fmt.Sprintf(tr("KW%02d / %d · Restbudget: %s h"), p.ISOWeek, p.Year, chartHours(p.Remaining))
		fmt.Fprintf(&b, `<g class="burn-week"><title>%s</title><rect x="%g" y="%g" width="%g" height="%g" fill="transparent"/><circle cx="%g" cy="%g" r="3" fill="%s"/></g>`,
			template.HTMLEscapeString(title), left, padT, right-left, plotH, x(i), y(p.Remaining), color)
	}

	b.WriteString(`</svg>`)
	return template.HTML(b.String()) // #nosec G203 -- numeric values only, no user input
}

// workloadColor picks the column colour by how close a month sits to the 8 h
// limit: green with room left, orange from 90 % on, red once exceeded.
func workloadColor(pct float64, over bool) string {
	switch {
	case over:
		return "#dc2626"
	case pct >= 90:
		return "#ea580c"
	default:
		return "#16a34a"
	}
}

// workloadTimelineSVG draws the average working time per Werktag month by month
// around today: history on the left, the plan on the right, today marked in
// between. Booked months are solid, planned ones translucent and dashed - the
// same separation the burn-up chart uses. The 8 h average and the 10 h
// single-day limit of §3 ArbZG are drawn as reference lines. Inputs are numeric
// plus controlled month labels, so the inline SVG carries no untrusted markup.
func workloadTimelineSVG(t forecast.WorkloadTimeline, languages ...string) template.HTML {
	tr := i18n.Translator(languages...)
	const (
		w        = 1000.0
		h        = 300.0
		padL     = 44.0
		padR     = 76.0 // room for the limit labels on the right
		padT     = 40.0 // room for the legend above the plot
		padB     = 50.0
		colLimit = "#dc2626"
		colLong  = "#94a3b8"
		colToday = "#1d4ed8"
		// The rolling average is the figure the law caps, so it gets the one
		// neutral, high-contrast colour: crossing the red limit line is the
		// statement the chart is there to make.
		colRolling = "#0f172a"
	)
	plotW := w - padL - padR
	plotH := h - padT - padB
	n := len(t.Months)
	if n == 0 {
		return template.HTML(fmt.Sprintf( // #nosec G203 -- constant SVG shell, numeric values only
			tr(`<svg viewBox="0 0 %g %g" class="workload" role="img" aria-label="Arbeitszeit je Werktag"><text x="%g" y="%g" font-size="13" fill="#94a3b8" text-anchor="middle">Noch keine Stunden erfasst.</text></svg>`),
			w, h, w/2, h/2))
	}

	// The scale always reaches the 10 h day limit, so both reference lines are
	// visible even in a quiet half-year.
	peak := forecast.LongDayHours
	for _, m := range t.Months {
		if m.PerDay > peak {
			peak = m.PerDay
		}
		if m.Rolling > peak {
			peak = m.Rolling
		}
	}
	step := niceStep(peak*1.1, 5)
	yMax := math.Ceil(peak*1.1/step) * step

	y := func(v float64) float64 { return padT + plotH*(1-v/yMax) }
	colW := plotW / float64(n)
	centerX := func(i int) float64 { return padL + colW*(float64(i)+0.5) }
	barW := colW * 0.56
	baseY := padT + plotH

	var b strings.Builder
	fmt.Fprintf(&b, tr(`<svg viewBox="0 0 %g %g" class="workload" role="img" aria-label="Arbeitszeit je Werktag">`), w, h)

	// legend: solid = already booked, translucent and dashed = planned
	lx := padL
	fmt.Fprintf(&b, `<rect x="%g" y="6" width="10" height="10" rx="2" fill="#334155"/>`, lx)
	fmt.Fprintf(&b, tr(`<text x="%g" y="15" font-size="11" fill="#475569">gebucht</text>`), lx+14)
	lx += 28 + estTextWidth(tr("gebucht"), 11)
	fmt.Fprintf(&b, `<rect x="%g" y="6" width="10" height="10" rx="2" fill="#334155" fill-opacity="0.4" stroke="#334155" stroke-dasharray="3 2"/>`, lx)
	fmt.Fprintf(&b, tr(`<text x="%g" y="15" font-size="11" fill="#475569">Forecast</text>`), lx+14)
	lx += 28 + estTextWidth("Forecast", 11)
	fmt.Fprintf(&b, `<line x1="%g" y1="11" x2="%g" y2="11" stroke="%s" stroke-width="2.5"/>`, lx, lx+14, colRolling)
	fmt.Fprintf(&b, `<circle cx="%g" cy="11" r="2.8" fill="%s"/>`, lx+7, colRolling)
	fmt.Fprintf(&b, tr(`<text x="%g" y="15" font-size="11" fill="#475569">Ø %d Monate (gleitend)</text>`), lx+18, t.Rolling)

	for v := 0.0; v <= yMax+step/2; v += step {
		yy := y(v)
		fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="#e2e8f0"/>`, padL, yy, padL+plotW, yy)
		fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="11" fill="#475569" text-anchor="end">%s</text>`),
			padL-7, yy+4, chartHours(round1(v)))
	}
	fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="#94a3b8"/>`, padL, padT, padL, baseY)
	fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="#94a3b8"/>`, padL, baseY, padL+plotW, baseY)

	// The two limits of §3 ArbZG: the average that has to hold over the whole
	// balancing period (solid) and the cap for a single Werktag (dashed).
	fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="%s" stroke-dasharray="5 3"/>`,
		padL, y(forecast.LongDayHours), padL+plotW, y(forecast.LongDayHours), colLong)
	fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="11" fill="%s" text-anchor="start">%s h/Tag</text>`),
		padL+plotW+7, y(forecast.LongDayHours)+4, colLong, chartHours(forecast.LongDayHours))
	fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="%s" stroke-width="2"/>`,
		padL, y(forecast.WorkdayLimitHours), padL+plotW, y(forecast.WorkdayLimitHours), colLimit)
	fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="11" font-weight="600" fill="%s" text-anchor="start">%s h Ø</text>`),
		padL+plotW+7, y(forecast.WorkdayLimitHours)+4, colLimit, chartHours(forecast.WorkdayLimitHours))

	// today, on its exact position inside the current month's column
	todayX := padL + colW*t.TodayPos
	fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="%s" stroke-width="1.5" stroke-dasharray="4 3"/>`,
		todayX, padT-8, todayX, baseY+6, colToday)
	fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="11" font-weight="600" fill="%s" text-anchor="middle">heute</text>`),
		todayX, padT-12, colToday)

	prevYear := 0
	for i, m := range t.Months {
		cx := centerX(i)
		if m.HasData {
			top := y(m.PerDay)
			col := workloadColor(m.PerDay/forecast.WorkdayLimitHours*100, m.Over)
			style := ""
			if m.Ahead {
				style = fmt.Sprintf(` fill-opacity="0.4" stroke="%s" stroke-dasharray="3 2"`, col)
			}
			fmt.Fprintf(&b, tr(`<rect x="%g" y="%g" width="%g" height="%g" rx="2" fill="%s"%s><title>%s</title></rect>`),
				cx-barW/2, top, barW, baseY-top, col, style, workloadMonthTitle(m, languages...))
			fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="10" font-weight="600" fill="#334155" text-anchor="middle">%s</text>`),
				cx, top-5, chartHours(m.PerDay))
		} else {
			fmt.Fprintf(&b, `<text x="%g" y="%g" font-size="11" fill="#cbd5e1" text-anchor="middle">–</text>`,
				cx, baseY-6)
		}
		fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="11" fill="#475569" text-anchor="middle">%s</text>`),
			cx, baseY+17, template.HTMLEscapeString(m.Label))
		if m.Year != prevYear {
			fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="10" font-weight="600" fill="#94a3b8" text-anchor="middle">%d</text>`),
				cx, baseY+31, m.Year)
			prevYear = m.Year
		}
	}

	// The rolling average on top of the columns: solid over what is booked,
	// dashed once it starts to rest on the forecast.
	var booked, planned strings.Builder
	for i, m := range t.Months {
		if !m.HasRolling {
			continue
		}
		point := fmt.Sprintf("%g,%g ", centerX(i), y(m.Rolling))
		if m.Ahead {
			planned.WriteString(point)
			continue
		}
		booked.WriteString(point)
		if m.Current {
			planned.WriteString(point) // the two halves have to meet
		}
	}
	if pts := strings.TrimSpace(booked.String()); pts != "" {
		fmt.Fprintf(&b, `<polyline fill="none" stroke="%s" stroke-width="2.5" points="%s"/>`, colRolling, pts)
	}
	if pts := strings.TrimSpace(planned.String()); pts != "" {
		fmt.Fprintf(&b, `<polyline fill="none" stroke="%s" stroke-width="2.5" stroke-dasharray="5 3" points="%s"/>`, colRolling, pts)
	}
	for i, m := range t.Months {
		if !m.HasRolling {
			continue
		}
		fmt.Fprintf(&b, tr(`<circle cx="%g" cy="%g" r="3.2" fill="%s"><title>%s</title></circle>`),
			centerX(i), y(m.Rolling), colRolling, workloadRollingTitle(m, t.Rolling, languages...))
	}

	b.WriteString(`</svg>`)
	return template.HTML(b.String()) // #nosec G203 -- numeric values + controlled month labels only
}

// workloadRollingTitle builds the escaped tooltip of one point of the rolling
// average - the balancing period the law measures.
func workloadRollingTitle(m forecast.WorkloadMonth, months int, languages ...string) string {
	tr := i18n.Translator(languages...)
	out := fmt.Sprintf(tr("Ø %d Monate bis %s %d&#10;%s h je Werktag (%s %% des Limits)&#10;Zeitraum ab %s"),
		months, template.HTMLEscapeString(m.Label), m.Year,
		chartHours(m.Rolling), chartHours(round1(m.Rolling/forecast.WorkdayLimitHours*100)), m.RollingFrom)
	if m.RollingOver {
		out += tr("&#10;Der Ausgleichszeitraum liegt über dem Limit.")
	}
	return out
}

// workloadMonthTitle builds the escaped, multi-line tooltip of one month. The
// chart carries no table any more, so this is where the detail lives.
func workloadMonthTitle(m forecast.WorkloadMonth, languages ...string) string {
	tr := i18n.Translator(languages...)
	kind := tr("gebucht")
	switch {
	case m.Ahead:
		kind = tr("geplant")
	case m.Current:
		kind = tr("gebucht + geplant")
	}
	return fmt.Sprintf(tr("%s %d · %s&#10;Ø %s h je Werktag (%s %% des Limits)&#10;%s h %s auf %d Werktage, davon %d mit Stunden"),
		template.HTMLEscapeString(m.Label), m.Year, m.Range,
		chartHours(m.PerDay), chartHours(round1(m.PerDay/forecast.WorkdayLimitHours*100)),
		chartHours(m.Hours), kind, m.Days, m.Filled)
}

// niceStep returns a rounded axis step (1/2/2.5/5 x 10^k) that splits max into
// roughly the requested number of gridlines.
func niceStep(max float64, want int) float64 {
	if max <= 0 || want < 1 {
		return 1
	}
	raw := max / float64(want)
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if step := m * mag; step >= raw {
			return step
		}
	}
	return 10 * mag
}

// progressSVG renders a compact cumulative burn-up chart of one period against
// its target. It draws **one continuous curve** that starts at zero: green
// (booked) up to `todayPos` and orange (projection incl. forecast) from there on
// - both halves meet in the same point, because everything before today is
// booked. `todayPos` is measured in sub-periods (0 = period start, len = end).
// The left axis carries the hours, the right one the same gridlines as a share
// of the target, so the target line is exactly the 100 % mark.
// Booked, forecast, projection and target are labelled as a centred row of
// pills above the plot so no figure competes with the curve. `wide` doubles the
// viewBox for the full-width fiscal-year chart, keeping the font sizes intact.
// Inputs are numeric plus controlled month labels, so the inline SVG carries no
// untrusted markup.
func progressSVG(labels []string, booked, projected []float64, target, todayPos float64, wide bool, periodStart time.Time, languages ...string) template.HTML {
	tr := i18n.Translator(languages...)
	const (
		padL = 48.0
		padT = 30.0
		padB = 40.0
	)
	// Without a target a percentage has no basis, so that axis is dropped.
	pctAxis := target > 0
	padR := 14.0
	if pctAxis {
		padR = 46.0
	}
	w, h := 560.0, 232.0
	class := "progress-chart"
	if wide {
		w, h = 1100.0, 300.0
		class = "progress-chart wide"
	}
	n := len(projected)
	plotW := w - padL - padR
	plotH := h - padT - padB
	if n < 1 {
		return template.HTML(fmt.Sprintf( // #nosec G203 -- constant SVG shell, numeric values only
			tr(`<svg viewBox="0 0 %g %g" class="%s" role="img" aria-label="Fortschritt"></svg>`), w, h, class))
	}
	if todayPos < 0 {
		todayPos = 0
	}
	if todayPos > float64(n) {
		todayPos = float64(n)
	}
	peak := target
	maxBooked := 0.0
	for i, v := range projected {
		if v > peak {
			peak = v
		}
		if i < len(booked) && booked[i] > maxBooked {
			maxBooked = booked[i]
		}
	}
	if maxBooked > peak {
		peak = maxBooked
	}
	if peak <= 0 {
		peak = 1
	}
	step := niceStep(peak, 4)
	yMax := math.Ceil(peak/step) * step
	if yMax <= 0 {
		yMax = step
	}
	// Position 0 is the start of the period (nothing booked yet), position k the
	// state after sub-period k - that is what makes the curve start at zero.
	x := func(i float64) float64 { return padL + plotW*i/float64(n) }
	y := func(val float64) float64 {
		if val < 0 {
			val = 0
		}
		return padT + plotH*(1-val/yMax)
	}
	valueAt := func(arr []float64, i int) float64 {
		switch {
		case i <= 0:
			return 0
		case i > len(arr):
			if len(arr) == 0 {
				return 0
			}
			return arr[len(arr)-1]
		default:
			return arr[i-1]
		}
	}

	const (
		colDone      = "#16a34a"
		colForecast  = "#2563eb"
		colProjected = "#ea580c"
		colTarget    = "#dc2626"
		colGrid      = "#e2e8f0"
		colAxis      = "#94a3b8"
	)

	var b strings.Builder
	viewH := h
	if pctAxis {
		viewH += 24
	}
	fmt.Fprintf(&b, tr(`<svg viewBox="0 0 %g %g" class="%s" role="img" aria-label="Fortschritt">`), w, viewH, class)

	// Booked, forecast, projection and target as a centred row of pills above the
	// plot, each in the colour of the thing it describes.
	forecastLeft := valueAt(projected, n) - valueAt(booked, n)
	if forecastLeft < 0 {
		forecastLeft = 0
	}
	pills := []struct{ color, text string }{
		{colDone, tr("Gebucht ") + chartHours(round1(valueAt(booked, n))) + " h"},
		{colForecast, "Forecast " + chartHours(round1(forecastLeft)) + " h"},
		{colProjected, tr("Hochrechnung ") + chartHours(round1(valueAt(projected, n))) + " h"},
	}
	if target > 0 {
		pills = append(pills, struct{ color, text string }{colTarget, tr("Ziel ") + chartHours(round1(target)) + " h"})
	}
	widths := make([]float64, len(pills))
	total := float64(len(pills)-1) * 8
	for i, p := range pills {
		widths[i] = estTextWidth(p.text, 11) + 18
		total += widths[i]
	}
	px := (w - total) / 2
	if px < 2 {
		px = 2
	}
	for i, p := range pills {
		fmt.Fprintf(&b, `<rect x="%g" y="2" width="%g" height="17" rx="8" fill="%s"/>`, px, widths[i], p.color)
		fmt.Fprintf(&b, tr(`<text x="%g" y="14" font-size="11" font-weight="600" fill="#ffffff" text-anchor="middle">%s</text>`),
			px+widths[i]/2, p.text)
		px += widths[i] + 8
	}

	// The target sits on the percentage axis at exactly 100 %, so it gets its own
	// label there; a gridline label too close to it would collide and is dropped.
	targetY := math.NaN()
	if pctAxis && target <= yMax {
		targetY = y(target)
	}
	for v := 0.0; v <= yMax+step/2; v += step {
		yy := y(v)
		fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="%s"/>`, padL, yy, padL+plotW, yy, colGrid)
		fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="11" fill="#475569" text-anchor="end">%s</text>`),
			padL-7, yy+4, chartHours(round1(v)))
		if pctAxis && (math.IsNaN(targetY) || math.Abs(yy-targetY) >= 13) {
			fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="11" fill="#475569" text-anchor="start">%s</text>`),
				padL+plotW+7, yy+4, chartPct(v/target*100))
		}
	}
	fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="%s"/>`, padL, padT, padL, padT+plotH, colAxis)
	fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="%s"/>`, padL, padT+plotH, padL+plotW, padT+plotH, colAxis)
	if pctAxis {
		fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="%s"/>`,
			padL+plotW, padT, padL+plotW, padT+plotH, colAxis)
	}
	if !math.IsNaN(targetY) {
		fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="11" font-weight="600" fill="%s" text-anchor="start">%s</text>`),
			padL+plotW+7, targetY+4, colTarget, chartPct(100))
	}

	if target > 0 && target <= yMax {
		ty := y(target)
		fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="%s" stroke-width="2"/>`,
			padL, ty, padL+plotW, ty, colTarget)
	}

	// The junction carries the booked total at today; the projection continues
	// from exactly this point, so both halves form one line. Booked hours only
	// exist on past days, so the sub-period today falls INTO already holds its
	// final booked value - interpolating it would understate the curve. Right on
	// a boundary no time has elapsed in the next sub-period yet, so the previous
	// one is the last that counts.
	lastDone := int(math.Floor(todayPos))
	bookedThrough := lastDone
	if todayPos > float64(lastDone) {
		bookedThrough = lastDone + 1
	}
	junction := valueAt(booked, bookedThrough)

	// Follow the exact vertices being drawn, including the partial-month junction.
	crossing, previousPos, previousHours := -1.0, 0.0, 0.0
	visit := func(pos, hours float64) {
		if target > 0 && crossing < 0 && previousHours < target && hours >= target {
			crossing = previousPos + (pos-previousPos)*(target-previousHours)/(hours-previousHours)
		}
		previousPos, previousHours = pos, hours
	}
	if todayPos > 0 {
		var area, line strings.Builder
		fmt.Fprintf(&area, "%g,%g ", x(0), padT+plotH)
		for i := 0; i <= lastDone; i++ {
			visit(float64(i), valueAt(booked, i))
			fmt.Fprintf(&area, "%g,%g ", x(float64(i)), y(valueAt(booked, i)))
			fmt.Fprintf(&line, "%g,%g ", x(float64(i)), y(valueAt(booked, i)))
		}
		if todayPos > float64(lastDone) {
			visit(todayPos, junction)
			fmt.Fprintf(&area, "%g,%g ", x(todayPos), y(junction))
			fmt.Fprintf(&line, "%g,%g ", x(todayPos), y(junction))
		}
		fmt.Fprintf(&area, "%g,%g", x(todayPos), padT+plotH)
		fmt.Fprintf(&b, `<polygon fill="%s" fill-opacity="0.16" points="%s"/>`, colDone, area.String())
		fmt.Fprintf(&b, `<polyline fill="none" stroke="%s" stroke-width="2.5" points="%s"/>`,
			colDone, strings.TrimSpace(line.String()))
	}
	if todayPos < float64(n) {
		var line strings.Builder
		visit(todayPos, junction)
		fmt.Fprintf(&line, "%g,%g ", x(todayPos), y(junction))
		for i := lastDone + 1; i <= n; i++ {
			visit(float64(i), valueAt(projected, i))
			fmt.Fprintf(&line, "%g,%g ", x(float64(i)), y(valueAt(projected, i)))
		}
		fmt.Fprintf(&b, `<polyline fill="none" stroke="%s" stroke-width="2.5" stroke-dasharray="5 3" points="%s"/>`,
			colProjected, strings.TrimSpace(line.String()))
	}

	for i := 1; i <= n; i++ {
		v := valueAt(projected, i)
		col := colProjected
		if float64(i) <= todayPos {
			col = colDone
			v = valueAt(booked, i)
		}
		fmt.Fprintf(&b, tr(`<circle cx="%g" cy="%g" r="2.6" fill="%s"><title>%s: %s h Hochrechnung, davon %s h gebucht</title></circle>`),
			x(float64(i)), y(v), col, template.HTMLEscapeString(shortLabel(labelAt(labels, i-1))),
			chartHours(round1(valueAt(projected, i))), chartHours(round1(valueAt(booked, i))))
	}

	// One label per sub-period, centred under the segment it covers
	stepX := 1
	if per := plotW / float64(n); per < 34 {
		stepX = int(34/per) + 1
	}
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="%s"/>`,
			x(float64(i+1)), padT+plotH, x(float64(i+1)), padT+plotH+4, colAxis)
		if i%stepX != 0 && i != n-1 {
			continue
		}
		fill := "#475569"
		weight := "400"
		if i == lastDone && todayPos > float64(i) && todayPos < float64(i+1) {
			fill, weight = colDone, "600" // the sub-period today falls into
		}
		fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="11" font-weight="%s" fill="%s" text-anchor="middle">%s</text>`),
			x(float64(i)+0.5), padT+plotH+18, weight, fill, template.HTMLEscapeString(shortLabel(labelAt(labels, i))))
	}

	if pctAxis {
		label := tr("Zielerreichung kann aktuell nicht geschätzt werden")
		color := "#475569"
		if crossing >= 0 {
			label, color = tr("Ziel voraussichtlich am "), colProjected
			if crossing <= todayPos {
				label, color = tr("Ziel wurde am "), colDone
			}
			label += progressDate(periodStart, crossing, n).Format("02.01.2006") + " erreicht"
			cx, cy := x(crossing), y(target)
			fmt.Fprintf(&b, `<line class="target-crossing-guide" x1="%g" y1="%g" x2="%g" y2="%g" stroke="%s" stroke-dasharray="3 3"/>`,
				cx, cy, cx, padT+plotH, color)
			fmt.Fprintf(&b, tr(`<circle class="target-crossing" cx="%g" cy="%g" r="4" fill="%s" stroke="#ffffff" stroke-width="1.5"><title>%s (aus der Monatskurve interpoliert)</title></circle>`),
				cx, cy, color, label)
		}
		fmt.Fprintf(&b, tr(`<text class="target-crossing-label" x="%g" y="%g" font-size="12" font-weight="600" fill="%s" text-anchor="middle">%s</text>`),
			w/2, h+12, color, label)
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String()) // #nosec G203 -- numeric values + controlled month labels only
}

// progressDate maps a fractional month-axis position to its calendar date.
// The right edge denotes the end of the period, not a day in the next period.
func progressDate(start time.Time, pos float64, months int) time.Time {
	if pos >= float64(months) {
		return start.AddDate(0, months, -1)
	}
	month := int(math.Floor(pos))
	from := start.AddDate(0, month, 0)
	to := start.AddDate(0, month+1, 0)
	return from.Add(time.Duration((pos - float64(month)) * float64(to.Sub(from))))
}

// labelAt returns the i-th label or an empty string when it is missing.
func labelAt(labels []string, i int) string {
	if i < len(labels) {
		return labels[i]
	}
	return ""
}

// goalFlowTitle builds the escaped, multi-line tooltip of a flow node: planned
// vs. already booked hours and, for the periods, the evenly split goal.
func goalFlowTitle(n forecast.GoalFlowNode, languages ...string) string {
	tr := i18n.Translator(languages...)
	head := template.HTMLEscapeString(n.Title)
	if n.StateLabel != "" {
		head += " · " + template.HTMLEscapeString(n.StateLabel)
	}
	body := fmt.Sprintf(tr("%s h geplant · %s h gebucht"), chartHours(n.Hours), chartHours(n.Booked))
	if n.Target > 0 {
		body += fmt.Sprintf(tr("&#10;Soll %s h · %s %% erreicht"), chartHours(n.Target), chartHours(n.PctOfTarget))
	}
	return head + "&#10;" + body
}

// goalFlowSVG renders the fiscal year's hours as a five-stage Sankey: projects
// feed the months, the months their quarter, the quarters their half-year and
// both halves the whole year. Every stage carries the same total, so all columns
// are equally tall and only the split differs. Ribbons keep the colour of their
// source and the period nodes are coloured by calendar progress (done/current/
// upcoming); on every stripe the already booked share is drawn opaque over the
// translucent planned hours. Project colours are sanitised and every label is
// HTML-escaped, so the markup emitted as template.HTML carries no untrusted
// content.
func goalFlowSVG(flow forecast.GoalFlow, languages ...string) template.HTML {
	tr := i18n.Translator(languages...)
	const (
		w      = 1200.0
		h      = 520.0
		padT   = 34.0
		padB   = 14.0
		padL   = 186.0 // room for the project names on the left
		padR   = 118.0 // room for the fiscal-year label on the right
		nodeW  = 26.0
		gap    = 5.0
		minLbl = 9.0 // below this node height a label would collide with its neighbour
	)
	plotW := w - padL - padR
	plotH := h - padT - padB

	if !flow.HasData {
		return template.HTML(fmt.Sprintf( // #nosec G203 -- constant SVG shell, numeric values only
			tr(`<svg viewBox="0 0 %g %g" class="goalflow" role="img" aria-label="Stundenfluss"><text x="%g" y="%g" font-size="13" fill="#94a3b8" text-anchor="middle">Noch keine Stunden im Fiskaljahr erfasst.</text></svg>`),
			w, h, w/2, h/2))
	}

	// One shared scale across all columns - otherwise the ribbons would not
	// match the node heights they connect.
	maxNodes := 0
	for _, st := range flow.Stages {
		if len(st) > maxNodes {
			maxNodes = len(st)
		}
	}
	barsH := plotH - float64(maxNodes-1)*gap
	if barsH < 40 {
		barsH = 40
	}
	scale := barsH / flow.Total

	type placed struct {
		node       forecast.GoalFlowNode
		stage, idx int
		x, top, ht float64
		outY, inY  float64
	}
	byID := make(map[string]*placed, maxNodes*len(flow.Stages))
	for si, st := range flow.Stages {
		x := padL + (plotW-nodeW)*float64(si)/float64(len(flow.Stages)-1)
		colH := barsH + float64(len(st)-1)*gap
		y := padT + (plotH-colH)/2
		for ni, n := range st {
			ht := scale * n.Hours
			p := &placed{node: n, stage: si, idx: ni, x: x, top: y, ht: ht}
			p.outY, p.inY = y, y
			byID[n.ID] = p
			y += ht + gap
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, tr(`<svg viewBox="0 0 %g %g" class="goalflow" role="img" aria-label="Stundenfluss vom Projekt bis zum Fiskaljahr">`), w, h)

	for si, name := range forecast.GoalFlowStages {
		if si >= len(flow.Stages) {
			break
		}
		x := padL + (plotW-nodeW)*float64(si)/float64(len(flow.Stages)-1) + nodeW/2
		fmt.Fprintf(&b, tr(`<text x="%g" y="18" font-size="11" font-weight="600" fill="#475569" text-anchor="middle">%s</text>`),
			x, template.HTMLEscapeString(tr(name)))
	}

	// Ribbons first (behind the nodes). Source-side offsets follow the target
	// order and target-side offsets the source order, so the bands do not cross
	// more than the data itself requires.
	idxOut := make([]int, 0, len(flow.Links))
	for i, l := range flow.Links {
		if byID[l.From] != nil && byID[l.To] != nil {
			idxOut = append(idxOut, i)
		}
	}
	idxIn := append([]int(nil), idxOut...)
	sort.SliceStable(idxOut, func(a, c int) bool {
		return byID[flow.Links[idxOut[a]].To].idx < byID[flow.Links[idxOut[c]].To].idx
	})
	sort.SliceStable(idxOut, func(a, c int) bool {
		return byID[flow.Links[idxOut[a]].From].idx < byID[flow.Links[idxOut[c]].From].idx
	})
	sort.SliceStable(idxIn, func(a, c int) bool {
		return byID[flow.Links[idxIn[a]].From].idx < byID[flow.Links[idxIn[c]].From].idx
	})
	sort.SliceStable(idxIn, func(a, c int) bool {
		return byID[flow.Links[idxIn[a]].To].idx < byID[flow.Links[idxIn[c]].To].idx
	})

	type slice struct{ top, bot float64 }
	target := make([]slice, len(flow.Links))
	for _, i := range idxIn {
		to := byID[flow.Links[i].To]
		ht := scale * flow.Links[i].Hours
		target[i] = slice{to.inY, to.inY + ht}
		to.inY += ht
	}
	for _, i := range idxOut {
		l := flow.Links[i]
		from, to := byID[l.From], byID[l.To]
		ht := scale * l.Hours
		a0, a1 := from.outY, from.outY+ht
		from.outY += ht
		t := target[i]
		x0, x1 := from.x+nodeW, to.x
		xc := (x0 + x1) / 2
		fmt.Fprintf(&b,
			tr(`<path class="ribbon" d="M%g %g C%g %g %g %g %g %g L%g %g C%g %g %g %g %g %g Z" fill="%s" fill-opacity="0.42"><title>%s → %s&#10;%s h</title></path>`),
			x0, a0, xc, a0, xc, t.top, x1, t.top,
			x1, t.bot, xc, t.bot, xc, a1, x0, a1, sanitizeColor(l.Color),
			template.HTMLEscapeString(l.FromLabel), template.HTMLEscapeString(l.ToLabel),
			chartHours(l.Hours))
	}

	last := len(flow.Stages) - 1
	for _, st := range flow.Stages {
		for _, n := range st {
			p := byID[n.ID]
			if p == nil {
				continue
			}
			title := goalFlowTitle(n, languages...)
			// The base stripe carries the planned hours; the opaque overlay on top
			// of it is the share that is already booked.
			col := sanitizeColor(n.Color)
			fmt.Fprintf(&b,
				tr(`<rect class="node" x="%g" y="%g" width="%g" height="%g" rx="2" fill="%s" fill-opacity="0.55"><title>%s</title></rect>`),
				p.x, p.top, nodeW, p.ht, col, title)
			if bh := scale * n.Booked; bh > 0 {
				if bh > p.ht {
					bh = p.ht
				}
				fmt.Fprintf(&b,
					tr(`<rect class="node" x="%g" y="%g" width="%g" height="%g" rx="2" fill="%s"><title>%s</title></rect>`),
					p.x, p.top+p.ht-bh, nodeW, bh, col, title)
			}
			if p.ht < minLbl {
				continue
			}
			cy := p.top + p.ht/2 + 3.5
			label := template.HTMLEscapeString(fmt.Sprintf("%s · %s h", n.Label, chartHours(n.Hours)))
			switch {
			case p.stage == 0:
				fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="11" fill="#334155" text-anchor="end">%s</text>`),
					p.x-8, cy, label)
			case p.stage == last:
				fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="11" font-weight="600" fill="#334155">%s</text>`),
					p.x+nodeW+8, cy, label)
			case p.ht >= 12:
				// A white halo keeps the label readable on both the translucent and
				// the opaque part of the stripe.
				fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="9" font-weight="600" fill="#1e293b" stroke="#ffffff" stroke-width="2.5" paint-order="stroke" text-anchor="middle">%s</text>`),
					p.x+nodeW/2, cy-0.5, template.HTMLEscapeString(n.Label))
			}
		}
	}

	b.WriteString(`</svg>`)
	return template.HTML(b.String()) // #nosec G203 -- sanitised colours + escaped labels; other values numeric
}

// sankeyGeom holds the shared horizontal geometry of the dashboard charts so
// the Sankey and the free-time chart below it sit on the exact same time axis.
type sankeyGeom struct {
	w, padL, padR, plotW, nodeW float64
	n                           int
}

func newSankeyGeom(n int) sankeyGeom {
	const (
		w    = 1200.0
		padL = 42.0
		padR = 18.0
	)
	plotW := w - padL - padR
	return sankeyGeom{w: w, padL: padL, padR: padR, plotW: plotW, nodeW: nodeWidth(n, plotW), n: n}
}

// nodeWidth scales a bucket's stacked bar to the room it actually has. With many
// buckets the bars stay narrow so the ribbons between them dominate (the classic
// sankey look); with only a handful a fixed narrow bar would leave nearly the
// whole chart empty, and a single bucket has no ribbons at all - there the bar
// may use a good part of the width.
func nodeWidth(n int, plotW float64) float64 {
	if n <= 1 {
		return plotW * 0.45
	}
	w := plotW / float64(n) * 0.32
	if w < 8 {
		w = 8
	}
	if w > 96 {
		w = 96
	}
	return w
}

// labelStep returns how many columns to skip between annotations so labels of
// the given width never collide. A whole fiscal year is ~52 week columns, far
// more than fit a label each.
func (g sankeyGeom) labelStep(textW float64) int {
	if g.n <= 1 {
		return 1
	}
	spacing := g.centerX(1) - g.centerX(0)
	if spacing <= 0 {
		return g.n
	}
	step := int(math.Ceil((textW + 6) / spacing))
	if step < 1 {
		step = 1
	}
	return step
}

// nodeX returns the left edge of bucket i's node column.
func (g sankeyGeom) nodeX(i int) float64 {
	if g.n <= 1 {
		return g.padL + (g.plotW-g.nodeW)/2
	}
	return g.padL + (g.plotW-g.nodeW)*float64(i)/float64(g.n-1)
}

// centerX returns the horizontal centre of bucket i.
func (g sankeyGeom) centerX(i int) float64 { return g.nodeX(i) + g.nodeW/2 }

// estTextWidth approximates the rendered width of a label, which is enough to
// lay out the in-chart legend without measuring actual glyphs.
func estTextWidth(s string, fontSize float64) float64 {
	return float64(len([]rune(s))) * fontSize * 0.55
}

// axisLabels appends the per-bucket week labels below the given baseline, every
// `step`-th column so they cannot overlap.
func axisLabels(b *strings.Builder, g sankeyGeom, buckets []forecast.SankeyBucket, y float64, step int) {
	for i, bk := range buckets {
		if i%step != 0 {
			continue
		}
		cx := g.centerX(i)
		fmt.Fprintf(b, `<text x="%g" y="%g" font-size="11" fill="#475569" text-anchor="middle">%s</text>`,
			cx, y, template.HTMLEscapeString(bk.Label))
		if bk.SubLabel != "" {
			fmt.Fprintf(b, `<text x="%g" y="%g" font-size="9" fill="#94a3b8" text-anchor="middle">%s</text>`,
				cx, y+12, template.HTMLEscapeString(bk.SubLabel))
		}
	}
}

// bucketLabelStep picks a common step for the axis labels and the per-column
// value labels, so both always sit on the same columns.
func bucketLabelStep(g sankeyGeom, buckets []forecast.SankeyBucket, value func(forecast.SankeyBucket) string, valueSize float64) int {
	widest := 0.0
	for _, bk := range buckets {
		if tw := estTextWidth(bk.Label, 11); tw > widest {
			widest = tw
		}
		if tw := estTextWidth(value(bk), valueSize); tw > widest {
			widest = tw
		}
	}
	return g.labelStep(widest)
}

// sankeyLegend lays the project legend out inside the chart and returns the
// drawable entries plus the number of rows they occupy.
type sankeyLegEntry struct {
	x, row float64
	color  string
	text   string
}

func sankeyLegend(g sankeyGeom, data forecast.SankeyData, maxRows int) ([]sankeyLegEntry, int) {
	var out []sankeyLegEntry
	x, row := g.padL, 0
	for i, p := range data.Projects {
		text := fmt.Sprintf("%s · %s h", p.Name, chartHours(data.ProjectTotals[p.ID]))
		ew := 13 + estTextWidth(text, 11)
		if x > g.padL && x+ew > g.padL+g.plotW {
			if row+1 >= maxRows {
				if rest := len(data.Projects) - i; rest > 0 {
					out = append(out, sankeyLegEntry{x: x, row: float64(row), text: fmt.Sprintf("+%d weitere", rest)})
				}
				break
			}
			row++
			x = g.padL
		}
		out = append(out, sankeyLegEntry{x: x, row: float64(row), color: sanitizeColor(p.Color), text: text})
		x += ew + 16
	}
	return out, row + 1
}

// sankeyBand is the vertical extent of one project's band inside a bucket.
type sankeyBand struct{ top, bot float64 }

// splitBand divides a band into one slot per weight, stacked bottom-up so the
// slots follow the same order as the stacked project bands.
func splitBand(bd sankeyBand, weights []float64) []sankeyBand {
	total := 0.0
	for _, w := range weights {
		total += w
	}
	out := make([]sankeyBand, len(weights))
	if total <= 0 {
		return out
	}
	h := bd.bot - bd.top
	y := bd.bot
	for i, w := range weights {
		hh := h * w / total
		out[i] = sankeyBand{top: y - hh, bot: y}
		y -= hh
	}
	return out
}

// pausedProjects returns the projects that have a band in `from` but none in
// `to` (the vacation project itself excluded), together with their hours in
// bucket `hoursIdx`. Those are the projects a vacation column interrupts.
func pausedProjects(data forecast.SankeyData, from, to map[string]sankeyBand, vacID string, hoursIdx int) ([]models.Project, []float64) {
	var ps []models.Project
	var weights []float64
	for _, p := range data.Projects {
		if p.ID == vacID {
			continue
		}
		if _, ok := from[p.ID]; !ok {
			continue
		}
		if _, ok := to[p.ID]; ok {
			continue
		}
		ps = append(ps, p)
		weights = append(weights, data.Buckets[hoursIdx].Hours[p.ID])
	}
	return ps, weights
}

// sankeySVG renders the dashboard utilization flow as a dependency-free inline
// SVG. Week buckets are evenly spaced columns across the full width; each
// project forms a coloured band whose height is proportional to its planned
// hours, and adjacent buckets are joined by translucent ribbons. Vertical
// dividers separate the weeks and the columns are annotated with their summed
// planned project hours. The project legend is drawn inside the
// chart. Vacation is an ordinary band, so a vacation week visibly absorbs the
// other projects' ribbons and releases them again afterwards. Project colours
// are sanitised and project names are HTML-escaped, so the emitted markup
// (returned as template.HTML) carries no untrusted content.
func sankeySVG(data forecast.SankeyData, languages ...string) template.HTML {
	tr := i18n.Translator(languages...)
	const (
		h        = 376.0 // ~20 % shorter than the original 470
		headroom = 30.0  // room above the tallest column for its value labels
		axisH    = 34.0  // week labels below the baseline
		legRowH  = 15.0
	)
	g := newSankeyGeom(len(data.Buckets))

	if g.n == 0 || data.MaxBucket <= 0 {
		return template.HTML(fmt.Sprintf( // #nosec G203 -- constant SVG shell, numeric values only
			tr(`<svg viewBox="0 0 %g %g" class="sankey" role="img" aria-label="Auslastung"><text x="%g" y="%g" font-size="13" fill="#94a3b8" text-anchor="middle">Keine geplanten Stunden im gewählten Zeitraum.</text></svg>`),
			g.w, h, g.w/2, h/2))
	}

	// The legend sits inside the chart, so lay it out first: it governs how much
	// vertical room is left for the plot itself.
	legend, legRows := sankeyLegend(g, data, 2)
	legendH := 0.0
	if len(legend) > 0 {
		legendH = 6 + float64(legRows)*legRowH + 6
	}
	plotTop := legendH + headroom
	plotH := h - plotTop - axisH
	baseY := plotTop + plotH

	yMax := data.MaxBucket * 1.1
	nodeX := g.nodeX
	scaleY := func(val float64) float64 { return plotH * val / yMax }

	// Per bucket, the top/bottom Y of each project's band (bottom-aligned stack).
	bands := make([]map[string]sankeyBand, g.n)
	for i, bk := range data.Buckets {
		bands[i] = make(map[string]sankeyBand, len(bk.Hours))
		y := baseY
		for _, p := range data.Projects {
			hh := bk.Hours[p.ID]
			if hh <= 0 {
				continue
			}
			bh := scaleY(hh)
			bands[i][p.ID] = sankeyBand{top: y - bh, bot: y}
			y -= bh
		}
	}

	// The vacation project is an ordinary band, but it also acts as the hub a
	// paused project flows into and comes back out of.
	vacID, vacName := "", ""
	for _, p := range data.Projects {
		if p.IsVacation() {
			vacID, vacName = p.ID, p.Name
			break
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, tr(`<svg viewBox="0 0 %g %g" class="sankey" role="img" aria-label="Auslastung">`), g.w, h)

	// in-chart legend
	for _, e := range legend {
		ly := 6 + e.row*legRowH
		if e.color != "" {
			fmt.Fprintf(&b, `<rect x="%g" y="%g" width="9" height="9" rx="2" fill="%s"/>`, e.x, ly+2, e.color)
		}
		fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="11" fill="#475569">%s</text>`),
			e.x+13, ly+11, template.HTMLEscapeString(e.text))
	}

	// y gridlines + hour labels (0, 50%, 100% of the scale)
	for _, frac := range []float64{0, 0.5, 1} {
		val := yMax * frac
		yy := baseY - scaleY(val)
		fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="#eef2f7"/>`, g.padL, yy, g.padL+g.plotW, yy)
		fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="10" fill="#94a3b8" text-anchor="end">%g</text>`), g.padL-6, yy+3, round1(val))
	}
	// left axis + baseline
	fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="#cbd5e1"/>`, g.padL, plotTop, g.padL, baseY)
	fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="#cbd5e1"/>`, g.padL, baseY, g.padL+g.plotW, baseY)

	// vertical dividers between the week columns
	for i := 0; i < g.n-1; i++ {
		x := (nodeX(i) + g.nodeW + nodeX(i+1)) / 2
		fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="#e2e8f0"/>`, x, plotTop, x, baseY+4)
	}

	// ribbons between adjacent buckets (behind the nodes)
	for i := 0; i < g.n-1; i++ {
		x0 := nodeX(i) + g.nodeW
		x1 := nodeX(i + 1)
		xc := (x0 + x1) / 2
		ribbon := func(a, c sankeyBand, color, title string) {
			fmt.Fprintf(&b,
				tr(`<path class="ribbon" d="M%g %g C%g %g %g %g %g %g L%g %g C%g %g %g %g %g %g Z" fill="%s" fill-opacity="0.3"><title>%s</title></path>`),
				x0, a.top, xc, a.top, xc, c.top, x1, c.top,
				x1, c.bot, xc, c.bot, xc, a.bot, x0, a.bot, color, title)
		}

		for _, p := range data.Projects {
			a, okA := bands[i][p.ID]
			c, okC := bands[i+1][p.ID]
			if !okA || !okC {
				continue
			}
			ribbon(a, c, sanitizeColor(p.Color), fmt.Sprintf("%s&#10;%s: %s h → %s: %s h",
				template.HTMLEscapeString(p.Name),
				template.HTMLEscapeString(data.Buckets[i].Label), chartHours(data.Buckets[i].Hours[p.ID]),
				template.HTMLEscapeString(data.Buckets[i+1].Label), chartHours(data.Buckets[i+1].Hours[p.ID])))
		}

		if vacID == "" {
			continue
		}
		// A project that pauses for a vacation column must not just stop: it flows
		// into the vacation band and comes back out of it on the far side. The
		// band is split proportionally, so the whole grey stripe is fed.
		if vac, ok := bands[i+1][vacID]; ok {
			ps, weights := pausedProjects(data, bands[i], bands[i+1], vacID, i)
			for k, slot := range splitBand(vac, weights) {
				ribbon(bands[i][ps[k].ID], slot, sanitizeColor(ps[k].Color),
					fmt.Sprintf("%s&#10;%s: %s h → %s (%s)",
						template.HTMLEscapeString(ps[k].Name),
						template.HTMLEscapeString(data.Buckets[i].Label), chartHours(data.Buckets[i].Hours[ps[k].ID]),
						template.HTMLEscapeString(vacName), template.HTMLEscapeString(data.Buckets[i+1].Label)))
			}
		}
		if vac, ok := bands[i][vacID]; ok {
			ps, weights := pausedProjects(data, bands[i+1], bands[i], vacID, i+1)
			for k, slot := range splitBand(vac, weights) {
				ribbon(slot, bands[i+1][ps[k].ID], sanitizeColor(ps[k].Color),
					fmt.Sprintf("%s&#10;%s (%s) → %s: %s h",
						template.HTMLEscapeString(ps[k].Name),
						template.HTMLEscapeString(vacName), template.HTMLEscapeString(data.Buckets[i].Label),
						template.HTMLEscapeString(data.Buckets[i+1].Label), chartHours(data.Buckets[i+1].Hours[ps[k].ID])))
			}
		}
	}

	// nodes (stacked project bands) + column annotations
	labelStep := bucketLabelStep(g, data.Buckets, func(bk forecast.SankeyBucket) string {
		return chartHours(bk.Total)
	}, 11)
	for i, bk := range data.Buckets {
		x := nodeX(i)
		cx := g.centerX(i)
		for _, p := range data.Projects {
			bd, ok := bands[i][p.ID]
			if !ok {
				continue
			}
			fmt.Fprintf(&b,
				tr(`<rect class="node" x="%g" y="%g" width="%g" height="%g" fill="%s" rx="1"><title>%s&#10;%s: %s h von %s h gesamt</title></rect>`),
				x, bd.top, g.nodeW, bd.bot-bd.top, sanitizeColor(p.Color),
				template.HTMLEscapeString(p.Name),
				template.HTMLEscapeString(bk.Label), chartHours(bk.Hours[p.ID]), chartHours(bk.Total))
		}
		if i%labelStep != 0 {
			continue
		}
		// summed planned hours above the stack (muted when empty)
		top := baseY - scaleY(bk.Total)
		fill := "#334155"
		if bk.Total == 0 {
			fill = "#cbd5e1"
			top = baseY
		}
		fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="11" font-weight="600" fill="%s" text-anchor="middle">%s</text>`),
			cx, top-6, fill, chartHours(bk.Total))
	}

	axisLabels(&b, g, data.Buckets, baseY+16, labelStep)

	b.WriteString(`</svg>`)
	return template.HTML(b.String()) // #nosec G203 -- sanitised colours + escaped names; other values numeric/controlled
}

// freeTimeSVG renders the remaining free working time per bucket as a column
// chart on the same time axis as the Sankey above it: capacity (weekdays minus
// public holidays) minus the planned hours, vacation included.
// Free time is green, columns below the zero line mark an overbooked bucket and
// are red.
func freeTimeSVG(data forecast.SankeyData, languages ...string) template.HTML {
	tr := i18n.Translator(languages...)
	const (
		h       = 190.0
		padT    = 26.0
		padB    = 46.0
		colFree = "#16a34a"
		colOver = "#dc2626"
	)
	g := newSankeyGeom(len(data.Buckets))
	plotH := h - padT - padB
	baseY := padT + plotH

	if g.n == 0 {
		return template.HTML(fmt.Sprintf( // #nosec G203 -- constant SVG shell, numeric values only
			tr(`<svg viewBox="0 0 %g %g" class="freetime" role="img" aria-label="Freie Kapazität"><text x="%g" y="%g" font-size="13" fill="#94a3b8" text-anchor="middle">Kein Zeitraum gewählt.</text></svg>`),
			g.w, h, g.w/2, h/2))
	}

	maxPos, maxNeg := 0.0, 0.0
	for _, bk := range data.Buckets {
		v := bk.FreeHours
		if v > maxPos {
			maxPos = v
		}
		if -v > maxNeg {
			maxNeg = -v
		}
	}
	span := (maxPos + maxNeg) * 1.15
	if span <= 0 {
		span = 1
	}
	// Keep a strip free below the deepest column so its value label never runs
	// into the week labels underneath.
	usableH := plotH - 16
	zeroY := padT + usableH*(maxPos*1.15)/span
	scale := func(v float64) float64 { return usableH * v / span }

	// Same width as the stacked bar of the Sankey above, so both charts line up
	// on the time axis they share.
	barW := g.nodeW

	var b strings.Builder
	fmt.Fprintf(&b, tr(`<svg viewBox="0 0 %g %g" class="freetime" role="img" aria-label="Freie Kapazität">`), g.w, h)

	// legend (top left) + zero line; laid out by estimated text width so a longer
	// label can never run into the next swatch
	lx := g.padL
	for _, l := range []struct{ color, text string }{{colFree, tr("Freie Kapazität")}, {colOver, tr("Überbucht")}} {
		fmt.Fprintf(&b, `<rect x="%g" y="4" width="9" height="9" rx="2" fill="%s"/>`, lx, l.color)
		fmt.Fprintf(&b, tr(`<text x="%g" y="13" font-size="11" fill="#475569">%s</text>`), lx+13, l.text)
		lx += 26 + estTextWidth(l.text, 11)
	}
	fmt.Fprintf(&b, `<line x1="%g" y1="%g" x2="%g" y2="%g" stroke="#cbd5e1"/>`, g.padL, zeroY, g.padL+g.plotW, zeroY)
	fmt.Fprintf(&b, `<text x="%g" y="%g" font-size="10" fill="#94a3b8" text-anchor="end">0</text>`, g.padL-6, zeroY+3)

	labelStep := bucketLabelStep(g, data.Buckets, func(bk forecast.SankeyBucket) string {
		return formatHours(bk.FreeHours)
	}, 10)
	for i, bk := range data.Buckets {
		cx := g.centerX(i)
		v := bk.FreeHours
		bh := scale(v)
		if bh < 0 {
			bh = -bh
		}
		y, col, labelY := zeroY-bh, colFree, zeroY-bh-5
		switch {
		case v < 0:
			y, col, labelY = zeroY, colOver, zeroY+bh+12
		case v == 0:
			bh, y, col, labelY = 2, zeroY-1, "#e2e8f0", zeroY-6
		}
		fmt.Fprintf(&b, tr(`<rect x="%g" y="%g" width="%g" height="%g" rx="2" fill="%s"><title>%s · %s h frei (Kapazität %s h, geplant %s h)</title></rect>`),
			cx-barW/2, y, barW, bh, col,
			template.HTMLEscapeString(bk.Label), formatHours(v), formatHours(bk.CapacityHours), formatHours(bk.Total))
		if i%labelStep != 0 {
			continue
		}
		textFill := "#166534"
		if v < 0 {
			textFill = "#b91c1c"
		}
		fmt.Fprintf(&b, tr(`<text x="%g" y="%g" font-size="10" font-weight="600" fill="%s" text-anchor="middle">%s</text>`),
			cx, labelY, textFill, formatHours(v))
	}

	axisLabels(&b, g, data.Buckets, baseY+16, labelStep)

	b.WriteString(`</svg>`)
	return template.HTML(b.String()) // #nosec G203 -- escaped labels; other values numeric/controlled
}

// chartHours formats a value for an inline SVG chart.
func chartHours(v float64) string { return formatHours(v) }

// chartPct formats a whole percentage for an inline SVG chart axis.
func chartPct(v float64) string {
	return strconv.FormatFloat(math.Round(v), 'f', 0, 64) + " %"
}

// shortLabel trims a label to its first three runes for compact chart axes.
func shortLabel(s string) string {
	r := []rune(s)
	if len(r) > 3 {
		return string(r[:3])
	}
	return s
}

// cumulative returns the running sum of vals (each rounded to 0.1).
func cumulative(vals []float64) []float64 {
	out := make([]float64, len(vals))
	run := 0.0
	for i, v := range vals {
		run += v
		out[i] = round1(run)
	}
	return out
}

var monthAbbrevDE = []string{
	"Jan", "Feb", "Mär", "Apr", "Mai", "Jun",
	"Jul", "Aug", "Sep", "Okt", "Nov", "Dez",
}

func monthAbbrev(m int) string {
	if m < 1 || m > 12 {
		return ""
	}
	return monthAbbrevDE[m-1]
}

func round1(f float64) float64 {
	return float64(int64(f*10+0.5)) / 10
}
