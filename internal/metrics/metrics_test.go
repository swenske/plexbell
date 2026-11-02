package metrics

import (
	"strings"
	"testing"
)

func TestWrite(t *testing.T) {
	r := New()
	r.Add("x_total", "X.", 1, "server", `a"b`)
	r.Add("x_total", "X.", 2, "server", `a"b`)
	r.Set("g", "G.", 5)
	var b strings.Builder
	if err := r.Write(&b); err != nil {
		t.Fatal(err)
	}
	want := "# HELP g G.\n# TYPE g gauge\ng 5\n# HELP x_total X.\n# TYPE x_total counter\nx_total{server=\"a\\\"b\"} 3\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
	if r.Get("x_total", "server", `a"b`) != 3 {
		t.Error("Get")
	}
}
