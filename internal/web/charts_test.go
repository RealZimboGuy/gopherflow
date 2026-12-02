package web

import (
	"regexp"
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

func TestBarChartSVG(t *testing.T) {
	s := string(barChartSVG([]int{2, 0, 4}, []int{0, 0, 1}, 40))
	if !strings.HasPrefix(s, "<svg") {
		t.Fatalf("want <svg: %s", s)
	}
	if n := strings.Count(s, `fill="#06b6d4"`); n < 2 {
		t.Errorf("want >=2 cyan rects, got %d", n)
	}
	if n := strings.Count(s, `fill="#f87171"`); n != 1 {
		t.Errorf("want 1 red rect, got %d", n)
	}
	if strings.Count(s, "<title>") < 3 {
		t.Errorf("want titles: %s", s)
	}
	assertNoNaN(t, s)

	s = string(barChartSVG([]int{1, 2}, nil, 40))
	if !strings.Contains(s, "<rect") {
		t.Errorf("nil errs: %s", s)
	}
	assertNoNaN(t, s)

	s = string(barChartSVG([]int{0, 0, 0}, []int{0, 0, 0}, 40))
	assertNoNaN(t, s)
	if !regexp.MustCompile(`^<svg.*</svg>$`).MatchString(s) {
		t.Errorf("bad svg: %s", s)
	}
	assertNoNaN(t, string(barChartSVG(nil, nil, 40)))
	assertNoNaN(t, string(barChartSVG([]int{3, -2}, []int{1}, 40)))
}
