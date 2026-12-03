package web

import (
	"slices"
	"strings"
	"testing"
)

func assertNoNaN(t *testing.T, s string) {
	t.Helper()
	if strings.Contains(s, "NaN") || strings.Contains(s, "Inf") {
		t.Fatalf("output contains NaN/Inf: %s", s)
	}
}

func TestSparklineSVG(t *testing.T) {
	s := string(sparklineSVG([]int{0, 5, 10}, 28, "#06b6d4"))
	if !strings.HasPrefix(s, "<svg") {
		t.Fatalf("want <svg prefix: %s", s)
	}
	if n := strings.Count(s, "<path"); n != 2 {
		t.Fatalf("want 2 paths, got %d", n)
	}
	assertNoNaN(t, s)
}

func TestSparklineEdgeCases(t *testing.T) {
	cases := map[string][]int{"nil": nil, "empty": {}, "single": {4}, "zeros": {0, 0, 0}, "negative": {-3, 5, -1}}
	for name, in := range cases {
		s := string(sparklineSVG(in, 28, "#06b6d4"))
		if !strings.HasPrefix(s, "<svg") || !strings.HasSuffix(s, "</svg>") {
			t.Errorf("%s: not a valid svg: %s", name, s)
		}
		assertNoNaN(t, s)
		if (name == "nil" || name == "empty") && strings.Contains(s, "<path") {
			t.Errorf("%s: want no path", name)
		}
	}
}

func TestSparklineColorSanitised(t *testing.T) {
	for _, bad := range []string{`"/><script>alert(1)</script>`, "red", "#12", "#zzzzzz", "#06b6d4\"", ""} {
		s := string(sparklineSVG([]int{1, 2}, 28, bad))
		if strings.Contains(s, "script") || strings.Contains(s, "red") || strings.Contains(s, "zzz") || strings.Contains(s, `\"\"`) {
			t.Errorf("color %q leaked: %s", bad, s)
		}
		if !strings.Contains(s, `stroke="#06b6d4"`) {
			t.Errorf("color %q: want fallback", bad)
		}
	}
	s := string(sparklineSVG([]int{1, 2}, 28, "#F87171"))
	if !strings.Contains(s, `stroke="#F87171"`) {
		t.Errorf("valid colour rejected: %s", s)
	}
	s = string(sparklineSVG([]int{1, 2}, 28, "#abc"))
	if !strings.Contains(s, `stroke="#abc"`) {
		t.Errorf("short hex rejected: %s", s)
	}
}

func TestAxisTicks(t *testing.T) {
	for max, want := range map[int][]int{
		0:   {0, 1},
		1:   {0, 1},
		3:   {0, 1, 2, 3},
		4:   {0, 1, 2, 3, 4},
		7:   {0, 2, 4, 6, 8},
		37:  {0, 10, 20, 30, 40},
		100: {0, 50, 100},
		950: {0, 500, 1000},
	} {
		if got := axisTicks(max); !slices.Equal(got, want) {
			t.Errorf("axisTicks(%d) = %v, want %v", max, got, want)
		}
	}
}

func TestBarChart(t *testing.T) {
	s := string(barChart([]int{2, 0, 4}, []int{0, 0, 1}, 40, []string{"10:00", "10:01", "10:02"}))
	if !strings.Contains(s, "<svg") || !strings.HasSuffix(s, "</svg></div></div>") {
		t.Fatalf("want a wrapped <svg>: %s", s)
	}
	if n := strings.Count(s, `fill="#06b6d4"`); n != 2 {
		t.Errorf("want 2 cyan rects, got %d", n)
	}
	if n := strings.Count(s, `fill="#f87171"`); n != 1 {
		t.Errorf("want 1 red rect, got %d", n)
	}
	// Every slot can be hovered, the empty one too.
	for _, want := range []string{
		`data-tip="10:00 · 2 runs, 0 errors"`,
		`data-tip="10:01 · 0 runs, 0 errors"`,
		`data-tip="10:02 · 4 runs, 1 error"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q: %s", want, s)
		}
	}
	// The y axis is labelled 0..4 and has a grid line per tick.
	for _, tick := range []string{">0</span>", ">1</span>", ">4</span>"} {
		if !strings.Contains(s, tick) {
			t.Errorf("missing axis label %q: %s", tick, s)
		}
	}
	if n := strings.Count(s, "<line"); n != 5 {
		t.Errorf("want 5 grid lines, got %d", n)
	}
	assertNoNaN(t, s)

	// Errors are a subset of runs: with a 0..4 axis in 40px (8px kept above the
	// top tick) one run is 8px, so 4 runs with 1 error is 24px of cyan under 8px of red.
	s = string(barChart([]int{4}, []int{1}, 40, nil))
	if !strings.Contains(s, `y="16.0" width="598.0" height="24.0" fill="#06b6d4"`) {
		t.Errorf("cyan part should be 3 of 4 runs tall: %s", s)
	}
	if !strings.Contains(s, `y="8.0" width="598.0" height="8.0" fill="#f87171"`) {
		t.Errorf("red part should be 1 of 4 runs tall and end at the top tick: %s", s)
	}
	// All runs errored: no cyan, red fills the bar; errors above runs are clamped.
	s = string(barChart([]int{4}, []int{9}, 40, nil))
	if strings.Contains(s, `fill="#06b6d4"`) || !strings.Contains(s, `y="8.0" width="598.0" height="32.0" fill="#f87171"`) {
		t.Errorf("all-error bar wrong: %s", s)
	}
	if !strings.Contains(s, `data-tip="4 runs, 4 errors"`) {
		t.Errorf("clamped tip wrong: %s", s)
	}
	// A label is escaped before it reaches the attribute.
	s = string(barChart([]int{1}, nil, 40, []string{`"><b>`}))
	if strings.Contains(s, `"><b>`) {
		t.Errorf("label not escaped: %s", s)
	}

	s = string(barChart([]int{1, 2}, nil, 40, nil))
	if !strings.Contains(s, `fill="#06b6d4"`) {
		t.Errorf("nil errs: %s", s)
	}
	assertNoNaN(t, s)
	assertNoNaN(t, string(barChart([]int{0, 0, 0}, []int{0, 0, 0}, 40, nil)))
	assertNoNaN(t, string(barChart(nil, nil, 40, nil)))
	assertNoNaN(t, string(barChart([]int{3, -2}, []int{1}, 40, nil)))
}
