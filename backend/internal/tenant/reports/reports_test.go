package reports

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
)

func TestCell(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "Aarav": "Aarav", "=HYPERLINK(\"x\")": "'=HYPERLINK(\"x\")", "+91": "'+91", "-2": "'-2",
		"@SUM(A1)": "'@SUM(A1)", "\tx": "'\tx", "\rx": "'\rx", "2026-12-18": "2026-12-18", "a=b": "a=b",
	} {
		if got := cell(in); got != want {
			t.Errorf("cell(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDateRange(t *testing.T) {
	for _, c := range []struct {
		from, to string
		ok       bool
	}{
		{"2026-12-01", "2026-12-01", true}, {"2026-09-17", "2026-12-18", true}, {"2026-09-16", "2026-12-18", false},
		{"2026-12-02", "2026-12-01", false}, {"2026-12-01", "x", false}, {"", "2026-12-01", false},
	} {
		_, _, err := dateRange(c.from, c.to)
		if (err == nil) != c.ok {
			t.Errorf("%s … %s: err %v, want ok %v", c.from, c.to, err, c.ok)
		}
	}
}

func TestTable(t *testing.T) {
	rows := [][]string{{"1", "=cmd", "Diya, \"D\""}, {"2", "", "ધ્રુવ"}}
	b, err := table([]string{"id", "a", "name"}, len(rows), func(i int) []string { return rows[i] })
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(b, bom) {
		t.Fatal("no BOM")
	}
	want := "id,a,name\r\n1,'=cmd,\"Diya, \"\"D\"\"\"\r\n2,,ધ્રુવ\r\n"
	if got := string(b[len(bom):]); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if _, err := table([]string{"x"}, maxRows+1, func(int) []string { return []string{"1"} }); !errors.Is(err, errTooLarge) {
		t.Fatalf("over the cap: %v", err)
	}
}

func TestFileSafe(t *testing.T) {
	if got := fileSafe(`24/117 "a"`); got != "24_117__a_" {
		t.Fatal(got)
	}
}

// TestKindPath: chi matches "{kind}.csv" inside one segment and huma hands the kind over without the suffix.
func TestKindPath(t *testing.T) {
	r := chi.NewMux()
	api := humachi.New(r, huma.DefaultConfig("t", "1"))
	type in struct {
		Kind string `path:"kind" enum:"boardings,trips"`
	}
	huma.Register(api, huma.Operation{OperationID: "k", Method: http.MethodGet, Path: PathReport, Responses: csvResponses()},
		func(_ context.Context, i *in) (*csvOut, error) { return download(i.Kind+".csv", []byte(i.Kind)), nil })
	for path, want := range map[string]int{"/api/school/reports/trips.csv": 200, "/api/school/reports/trips": 404,
		"/api/school/reports/other.csv": 422} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want {
			t.Errorf("%s = %d, want %d", path, w.Code, want)
		}
		if want == 200 && (w.Body.String() != "trips" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") ||
			w.Header().Get("Content-Disposition") != `attachment; filename="trips.csv"`) {
			t.Errorf("%s: %q %v", path, w.Body.String(), w.Header())
		}
	}
}
