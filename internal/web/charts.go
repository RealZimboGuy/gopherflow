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

// barChartSVG renders one bar per value (viewBox width 600). errs[i] is the
// part of values[i] that errored (errs may be nil or shorter than values): it
// is drawn in red at the top of the bar, clamped to the bar, never added to it.
func barChartSVG(values []int, errs []int, height int) template.HTML {
	const w = 600
	var b strings.Builder
	b.WriteString(svgOpen(w, height))
	fmt.Fprintf(&b, `<line x1="0" x2="%d" y1="%.1f" y2="%.1f" stroke="#e2e8f0"/>`, w, float64(height)-.5, float64(height)-.5)
	if len(values) > 0 {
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
		scale := float64(height-4) / float64(max)
		bw := float64(w) / float64(len(values))
		for i, v := range values {
			v = nonNegative(v)
			if v == 0 {
				continue
			}
			e := min(errAt(i), v)
			okH := float64(v-e) * scale
			errH := float64(e) * scale
			if e > 0 && errH < 1 {
				errH = 1 // keep a single error visible on a tall bar
			}
			x := float64(i)*bw + 1
			fmt.Fprintf(&b, `<g><title>%d runs, %d errors</title>`, v, e)
			if v > e {
				fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s"/>`,
					x, float64(height)-okH, bw-2, okH, chartDefaultColor)
			}
			if e > 0 {
				fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s"/>`,
					x, float64(height)-okH-errH, bw-2, errH, chartErrorColor)
			}
			b.WriteString(`</g>`)
		}
	}
	b.WriteString("</svg>")
	return template.HTML(b.String())
}
