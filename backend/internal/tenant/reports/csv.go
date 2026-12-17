package reports

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// maxRows is the most data rows one CSV holds; the queries fetch maxRows+1 to tell.
const maxRows = 50_000

var errTooLarge = httpx.NewError(http.StatusUnprocessableEntity, "report_too_large",
	"That report has more than 50,000 rows. Pick a shorter range or one route.")

// bom makes Excel read the file as UTF-8 (Gujarati and Hindi names).
var bom = []byte{0xEF, 0xBB, 0xBF}

// cell neutralises a value a spreadsheet would run as a formula (OWASP "CSV injection"): a leading =, +, -, @, tab or
// CR gets a leading apostrophe.
func cell(s string) string {
	if s != "" {
		switch s[0] {
		case '=', '+', '-', '@', '\t', '\r':
			return "'" + s
		}
	}
	return s
}

func str(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func id(n *int64) string {
	if n == nil {
		return ""
	}
	return strconv.FormatInt(*n, 10)
}

// table builds a CSV: the header, then rows; more than maxRows rows → errTooLarge.
func table(header []string, n int, row func(i int) []string) ([]byte, error) {
	if n > maxRows {
		return nil, errTooLarge
	}
	var buf bytes.Buffer
	buf.Write(bom)
	w := csv.NewWriter(&buf)
	w.UseCRLF = true
	if err := w.Write(header); err != nil {
		return nil, fmt.Errorf("reports: csv: %w", err)
	}
	for i := range n {
		r := row(i)
		for j := range r {
			r[j] = cell(r[j])
		}
		if err := w.Write(r); err != nil {
			return nil, fmt.Errorf("reports: csv: %w", err)
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, fmt.Errorf("reports: csv: %w", err)
	}
	return buf.Bytes(), nil
}

// csvOut is a CSV download.
type csvOut struct {
	ContentType        string `header:"Content-Type"`
	ContentDisposition string `header:"Content-Disposition"`
	CacheControl       string `header:"Cache-Control"`
	Body               []byte
}

func download(name string, body []byte) *csvOut {
	return &csvOut{ContentType: "text/csv; charset=utf-8", CacheControl: "private, no-store",
		ContentDisposition: `attachment; filename="` + name + `"`, Body: body}
}

// csvResponses documents the 200 as text/csv in the OpenAPI document.
func csvResponses() map[string]*huma.Response {
	return map[string]*huma.Response{"200": {Description: "CSV (UTF-8 with BOM, IST times)",
		Content: map[string]*huma.MediaType{"text/csv": {Schema: &huma.Schema{Type: huma.TypeString}}}}}
}
