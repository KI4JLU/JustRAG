package fetcher

import (
	"strings"
	"testing"
)

func TestShouldEscalate(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		res  *Result
		want bool
	}{
		{
			name: "200 with substantial markdown",
			res:  &Result{StatusCode: 200, Markdown: largeBody(800)},
			want: false,
		},
		{
			name: "403 with cloudflare marker",
			res:  &Result{StatusCode: 403, HTML: `<title>Just a moment...</title>`},
			want: true,
		},
		{
			name: "503 with anubis marker",
			res:  &Result{StatusCode: 503, HTML: `meta name="anubis_version"`},
			want: true,
		},
		{
			name: "200 but tiny markdown and JS-heavy body",
			res: &Result{
				StatusCode: 200,
				Markdown:   "x",
				HTML:       `<html><body><div id="root"></div><script></script><script></script><script></script><script></script><script></script><script></script></body></html>`,
			},
			want: true,
		},
		{
			name: "404 dead URL — do NOT escalate",
			res:  &Result{StatusCode: 404, HTML: ""},
			want: false,
		},
		{
			name: "nil result",
			res:  nil,
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := shouldEscalate(tc.res); got != tc.want {
				t.Errorf("shouldEscalate=%v want=%v", got, tc.want)
			}
		})
	}
}

// Oracle: a short page the plain fetch read is not lost because the site
// refuses the browser; a bot check or an unrendered shell never passes for one.
func TestKeepTier1(t *testing.T) {
	t.Parallel()
	short := Result{StatusCode: 200, Markdown: "Opening hours: 9 to 5", HTML: strings.Repeat("<script></script>", 6)}
	with := func(fn func(*Result)) Result { r := short; fn(&r); return r }
	cases := []struct {
		name   string
		t1     Result
		status int
		want   bool
	}{
		{"browser refused", short, 403, true},
		{"browser got the page", short, 200, false},
		{"browser status unknown", short, 0, false},
		{"plain fetch read nothing", with(func(r *Result) { r.Markdown = " " }), 403, false},
		{"plain fetch got an error", with(func(r *Result) { r.StatusCode = 503 }), 403, false},
		{"challenge page", with(func(r *Result) { r.HTML += "DataDome" }), 403, false},
		{"empty app shell", with(func(r *Result) { r.HTML += `<div id="root"></div>` }), 403, false},
		{"next.js shell", with(func(r *Result) { r.HTML += "__NEXT_DATA__" }), 403, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := keepTier1(&tc.t1, &Result{StatusCode: tc.status}); got != tc.want {
				t.Errorf("keepTier1 = %v, want %v", got, tc.want)
			}
		})
	}
}

func largeBody(n int) string {
	return strings.Repeat("a", n)
}
