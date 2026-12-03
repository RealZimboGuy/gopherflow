package web

import (
	"fmt"
	"html/template"
	"strings"
)

const (
	chartDefaultColor = "#06b6d4"
	chartErrorColor   = "#f87171"
)

// safeChartColor returns color when it is "#" plus 3 or 6 hex digits,
// otherwise the default cyan. The SVG is emitted as unescaped template.HTML,
// so nothing else may reach an attribute.
func safeChartColor(color string) string {
	if len(color) != 4 && len(color) != 7 {
		return chartDefaultColor
	}
	if color[0] != '#' {
		return chartDefaultColor
	}
	for _, c := range color[1:] {
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return chartDefaultColor
		}
	}
	return color
}

func nonNegative(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

func svgOpen(w, h int) string {
	return fmt.Sprintf(`<svg viewBox="0 0 %d %d" preserveAspectRatio="none" style="width:100%%;height:%dpx;display:block">`, w, h, h)
}

// sparklineSVG renders an area sparkline (viewBox width 300). Negative values count as 0.
func sparklineSVG(values []int, height int, color string) template.HTML {
	const w = 300
	color = safeChartColor(color)
	var b strings.Builder
	b.WriteString(svgOpen(w, height))
	if len(values) > 0 {
		pts := values
		if len(pts) == 1 { // a single sample is drawn as a flat line across the width
			pts = []int{pts[0], pts[0]}
		}
		max := 1
		for _, v := range pts {
			if v > max {
				max = v
			}
		}
		var line strings.Builder
		for i, v := range pts {
			cmd := "L"
			if i == 0 {
				cmd = "M"
			}
			x := float64(i) * w / float64(len(pts)-1)
			y := float64(height) - 2 - float64(nonNegative(v))/float64(max)*float64(height-5)
			fmt.Fprintf(&line, "%s%.1f %.1f ", cmd, x, y)
		}
		d := strings.TrimSpace(line.String())
		fmt.Fprintf(&b, `<path d="%s L%d %d L0 %d Z" fill="%s" opacity=".15"/>`, d, w, height, height, color)
		fmt.Fprintf(&b, `<path d="%s" fill="none" stroke="%s" stroke-width="1.5" vector-effect="non-scaling-stroke"/>`, d, color)
	}
	b.WriteString("</svg>")
	return template.HTML(b.String())
}

// chartTopPad is the space kept above the tallest tick so its label is not clipped.
const chartTopPad = 8

// axisTicks returns evenly spaced whole-number ticks from 0 up to the first
// one at or above max, at most five steps apart (1, 2, 5, 10, 20, 50, ...).
func axisTicks(max int) []int {
	if max < 1 {
		max = 1
	}
	step := 1
	for pow := 1; ; pow *= 10 {
		found := false
		for _, m := range []int{1, 2, 5} {
			if m*pow*4 >= max {
				step, found = m*pow, true
				break
			}
		}
		if found {
			break
		}
	}
	ticks := []int{0}
	for t := step; ; t += step {
		ticks = append(ticks, t)
		if t >= max {
			return ticks
		}
	}
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// barChart renders one bar per value with a y axis on the left. errs[i] is the
// part of values[i] that errored (errs may be nil or shorter than values): it
// is drawn in red at the top of the bar, clamped to the bar, never added to it.
// Every slot, empty ones included, carries a full-height hover target whose
// data-tip is "<label> · N runs, M errors"; labels may be nil or shorter than
// values. The page shows data-tip in a floating box (see chart_tip_script).
func barChart(values []int, errs []int, height int, labels []string) template.HTML {
	const w = 600
	errAt := func(i int) int {
		if i < len(errs) {
			return nonNegative(errs[i])
		}
		return 0
	}
	max := 1
	for _, v := range values {
		if v > max {
			max = v
		}
	}
	ticks := axisTicks(max)
	top := ticks[len(ticks)-1]
	scale := float64(height-chartTopPad) / float64(top)
	yOf := func(v int) float64 { return float64(height) - float64(v)*scale }

	var b strings.Builder
	fmt.Fprintf(&b, `<div class="flex"><div class="relative w-10 shrink-0 text-xs text-slate-400" style="height:%dpx">`, height)
	for _, t := range ticks {
		fmt.Fprintf(&b, `<span class="absolute right-2" style="top:%.1fpx;transform:translateY(-50%%)">%d</span>`, yOf(t), t)
	}
	b.WriteString(`</div><div class="flex-1 min-w-0">`)
	b.WriteString(svgOpen(w, height))
	for _, t := range ticks {
		y := yOf(t)
		if t == 0 {
			y -= .5
		}
		fmt.Fprintf(&b, `<line x1="0" x2="%d" y1="%.1f" y2="%.1f" stroke="#e2e8f0" vector-effect="non-scaling-stroke"/>`, w, y, y)
	}
	if len(values) > 0 {
		bw := float64(w) / float64(len(values))
		for i, v := range values {
			v = nonNegative(v)
			e := min(errAt(i), v)
			x := float64(i)*bw + 1
			if v > 0 {
				okH := float64(v-e) * scale
				errH := float64(e) * scale
				if e > 0 && errH < 1 {
					errH = 1 // keep a single error visible on a tall bar
				}
				if v > e {
					fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s"/>`,
						x, float64(height)-okH, bw-2, okH, chartDefaultColor)
				}
				if e > 0 {
					fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s"/>`,
						x, float64(height)-okH-errH, bw-2, errH, chartErrorColor)
				}
			}
			tip := plural(v, "run") + ", " + plural(e, "error")
			if i < len(labels) && labels[i] != "" {
				tip = labels[i] + " · " + tip
			}
			fmt.Fprintf(&b, `<rect class="chart-hit" data-tip="%s" x="%.1f" y="0" width="%.1f" height="%d" fill="#0891b2" fill-opacity="0"/>`,
				template.HTMLEscapeString(tip), float64(i)*bw, bw, height)
		}
	}
	b.WriteString("</svg></div></div>")
	return template.HTML(b.String())
}
