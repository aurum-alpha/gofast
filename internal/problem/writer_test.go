package problem

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/j27-aurum/gofast/internal/requestid"
)

const testBase = "https://errors.aurumalpha.com/gofast"

var uuidV7 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// answer serves one request through h and decodes the problem document it
// answered, holding the parts of the profile every answer shares.
func answer(t *testing.T, h http.Handler, r *http.Request) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)

	if got := rec.Header().Get("Content-Type"); got != "application/problem+json" {
		t.Fatalf("Content-Type = %q, want application/problem+json", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("body is not JSON: %v\n%s", err, rec.Body.String())
	}
	for _, member := range []string{"type", "title", "status", "detail", "request_id"} {
		if _, ok := doc[member]; !ok {
			t.Fatalf("the document has no %q: %s", member, rec.Body.String())
		}
	}
	if status, _ := doc["status"].(float64); int(status) != rec.Code {
		t.Fatalf("status member %v, HTTP status %d", doc["status"], rec.Code)
	}
	if detail, _ := doc["detail"].(string); strings.TrimSpace(detail) == "" {
		t.Fatalf("empty detail: %s", rec.Body.String())
	}
	id, _ := doc["request_id"].(string)
	if !uuidV7.MatchString(id) {
		t.Fatalf("request_id %q is not a UUIDv7", id)
	}
	if got := rec.Header().Get("X-Request-Id"); got != id {
		t.Fatalf("X-Request-Id %q, request_id %q", got, id)
	}
	return rec, doc
}

func TestNewRefusesABaseThatIsNotOne(t *testing.T) {
	for name, base := range map[string]string{
		"empty":          "",
		"not https":      "http://errors.aurumalpha.com/gofast",
		"relative":       "/gofast",
		"trailing slash": "https://errors.aurumalpha.com/gofast/",
		"query":          "https://errors.aurumalpha.com/gofast?v=1",
		"fragment":       "https://errors.aurumalpha.com/gofast#types",
		"upper host":     "https://Errors.aurumalpha.com/gofast",
		"about:blank":    "about:blank",
	} {
		t.Run(name, func(t *testing.T) {
			w, err := New(base)
			if err == nil {
				t.Fatalf("New(%q) = %v, want an error", base, w)
			}
			if !strings.Contains(err.Error(), "base") {
				t.Fatalf("the error does not say what is wrong: %v", err)
			}
		})
	}
	if _, err := New(testBase); err != nil {
		t.Fatalf("New(%q): %v", testBase, err)
	}
}

func TestMustNewPanicsOnABadBase(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("MustNew did not panic")
		}
	}()
	MustNew("")
}

func TestWriteAnswersTheTypesStatusAndTitle(t *testing.T) {
	p := MustNew(testBase)
	for _, slug := range Slugs() {
		if slug == InvalidRequest || slug == InternalError {
			continue // each has its own method
		}
		t.Run(slug.String(), func(t *testing.T) {
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				p.Write(w, r, slug, "what happened this time")
			})
			rec, doc := answer(t, h, httptest.NewRequest(http.MethodPost, "/api/things/a%20b?x=1", nil))
			if rec.Code != slug.Status() {
				t.Fatalf("status %d, want %d", rec.Code, slug.Status())
			}
			if doc["type"] != testBase+"/"+slug.String() {
				t.Fatalf("type = %v", doc["type"])
			}
			if doc["title"] != slug.Title() {
				t.Fatalf("title = %v, want %q", doc["title"], slug.Title())
			}
			if doc["detail"] != "what happened this time" {
				t.Fatalf("detail = %v", doc["detail"])
			}
			if doc["instance"] != "/api/things/a%20b" {
				t.Fatalf("instance = %v", doc["instance"])
			}
			if _, has := doc["errors"]; has {
				t.Fatalf("errors on a type that does not carry it: %v", doc)
			}
		})
	}
}

func TestWriteOfAnUnknownSlugIsAnInternalError(t *testing.T) {
	p := MustNew(testBase)
	for _, slug := range []Slug{"made-up", InvalidRequest} {
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { p.Write(w, r, slug, "x") })
		rec, doc := answer(t, h, httptest.NewRequest(http.MethodGet, "/api/x", nil))
		if rec.Code != http.StatusInternalServerError || doc["type"] != testBase+"/internal-error" {
			t.Fatalf("%s: %d %v", slug, rec.Code, doc)
		}
	}
}

func TestBlankAnswersAboutBlankWithTheStatusPhrase(t *testing.T) {
	p := MustNew(testBase)
	for status, title := range map[int]string{
		http.StatusNotFound:              "Not Found",
		http.StatusMethodNotAllowed:      "Method Not Allowed",
		http.StatusRequestEntityTooLarge: "Content Too Large",
		http.StatusServiceUnavailable:    "Service Unavailable",
	} {
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { p.Blank(w, r, status, "why") })
		rec, doc := answer(t, h, httptest.NewRequest(http.MethodGet, "/api/x", nil))
		if rec.Code != status || doc["type"] != "about:blank" || doc["title"] != title {
			t.Fatalf("%d: got %d %v", status, rec.Code, doc)
		}
	}
}

// about:blank says the status is the whole story. A status with a class of
// its own has a type, so Blank refuses it rather than answer one without.
func TestBlankRefusesAStatusThatHasAClass(t *testing.T) {
	p := MustNew(testBase)
	for _, status := range []int{http.StatusBadRequest, http.StatusConflict, http.StatusInternalServerError, http.StatusBadGateway} {
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { p.Blank(w, r, status, "why") })
		rec, doc := answer(t, h, httptest.NewRequest(http.MethodGet, "/api/x", nil))
		if rec.Code != http.StatusInternalServerError || doc["type"] != testBase+"/internal-error" {
			t.Fatalf("%d: got %d %v", status, rec.Code, doc)
		}
	}
}

func TestInternalLogsTheErrorAndNeverAnswersIt(t *testing.T) {
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	p := MustNew(testBase)
	secret := errors.New("open /data/private/attrs.db: permission denied")
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.Internal(w, r, "reading the channel attributes", secret)
	})
	rec, doc := answer(t, h, httptest.NewRequest(http.MethodGet, "/api/cache", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
	if doc["type"] != testBase+"/internal-error" || doc["title"] != "Internal error" {
		t.Fatalf("%v", doc)
	}
	if body := rec.Body.String(); strings.Contains(body, "/data/private") || strings.Contains(body, "permission denied") {
		t.Fatalf("the answer carries the error's text: %s", body)
	}
	if !strings.Contains(doc["detail"].(string), "reading the channel attributes") {
		t.Fatalf("detail does not say what was being done: %v", doc["detail"])
	}
	id := doc["request_id"].(string)
	if line := logged.String(); !strings.Contains(line, id) || !strings.Contains(line, "permission denied") {
		t.Fatalf("the log line does not carry the request id and the error: %s", line)
	}
}

func TestInvalidCarriesOneEntryPerRefusedField(t *testing.T) {
	p := MustNew(testBase)
	one := FieldError{Field: "limit", Rule: RuleFormat, Message: "limit must be a non-negative integer"}
	two := FieldError{Field: "from", Rule: RuleInvalid, Message: "from must be before to"}

	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { p.Invalid(w, r, one) })
	rec, doc := answer(t, h, httptest.NewRequest(http.MethodGet, "/api/x?limit=-1", nil))
	if rec.Code != http.StatusUnprocessableEntity || doc["type"] != testBase+"/invalid-request" || doc["title"] != "Invalid request" {
		t.Fatalf("%d %v", rec.Code, doc)
	}
	if doc["detail"] != one.Message {
		t.Fatalf("detail = %v", doc["detail"])
	}
	entries, _ := doc["errors"].([]any)
	if len(entries) != 1 {
		t.Fatalf("errors = %v", doc["errors"])
	}
	entry, _ := entries[0].(map[string]any)
	if entry["field"] != "limit" || entry["rule"] != "format" || entry["message"] != one.Message {
		t.Fatalf("entry = %v", entry)
	}

	h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { p.Invalid(w, r, one, two) })
	_, doc = answer(t, h, httptest.NewRequest(http.MethodGet, "/api/x", nil))
	if entries, _ := doc["errors"].([]any); len(entries) != 2 {
		t.Fatalf("errors = %v", doc["errors"])
	}
	if doc["detail"] != "2 fields were refused" {
		t.Fatalf("detail = %v", doc["detail"])
	}
}

func TestMethodNotAllowedNamesTheMethodsInAllow(t *testing.T) {
	p := MustNew(testBase)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.MethodNotAllowed(w, r, http.MethodGet, http.MethodPut)
	})
	rec, doc := answer(t, h, httptest.NewRequest(http.MethodDelete, "/api/config", nil))
	if rec.Code != http.StatusMethodNotAllowed || doc["type"] != "about:blank" {
		t.Fatalf("%d %v", rec.Code, doc)
	}
	if got := rec.Header().Get("Allow"); got != "GET, PUT" {
		t.Fatalf("Allow = %q", got)
	}
}

// The id is the one the middleware minted for the request, so the body, the
// header and the access log line all name the same request.
func TestTheDocumentCarriesTheMiddlewaresRequestID(t *testing.T) {
	p := MustNew(testBase)
	var minted string
	h := requestid.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		minted = requestid.FromContext(r.Context())
		p.Write(w, r, ResourceNotFound, "no such thing")
	}))
	r := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	r.Header.Set("X-Request-Id", "caller-chosen")
	rec, doc := answer(t, h, r)
	if doc["request_id"] != minted || rec.Header().Get("X-Request-Id") != minted {
		t.Fatalf("minted %q, body %v, header %q", minted, doc["request_id"], rec.Header().Get("X-Request-Id"))
	}
	if strings.Contains(rec.Body.String(), "caller-chosen") {
		t.Fatal("the caller's own id reached the answer")
	}
}

func TestObservedSeesEveryDocumentAndLeavesTheOriginalAlone(t *testing.T) {
	p := MustNew(testBase)
	var seen []Document
	observed := p.Observed(func(d Document) { seen = append(seen, d) })

	observed.Write(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/x", nil), StaleRevision, "d")
	p.Write(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/x", nil), StaleRevision, "d")

	if len(seen) != 1 {
		t.Fatalf("observed %d documents, want 1", len(seen))
	}
	if seen[0].Type != testBase+"/stale-revision" || seen[0].RequestID == "" || seen[0].Instance != "/api/x" {
		t.Fatalf("%+v", seen[0])
	}
}

func TestRecoverAnswersAPanicAsAnInternalError(t *testing.T) {
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	p := MustNew(testBase)
	h := p.Recover(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("index out of range [3] with length 2")
	}))
	rec, doc := answer(t, h, httptest.NewRequest(http.MethodGet, "/api/x", nil))
	if rec.Code != http.StatusInternalServerError || doc["type"] != testBase+"/internal-error" {
		t.Fatalf("%d %v", rec.Code, doc)
	}
	for _, leak := range []string{"index out of range", "goroutine", ".go:"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Fatalf("the answer carries %q: %s", leak, rec.Body.String())
		}
	}
}

func TestRecoverLeavesABegunResponseAlone(t *testing.T) {
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	p := MustNew(testBase)
	h := p.Recover(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial"))
		panic("late")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/x", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "partial" {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
}

func TestRecoverPassesAnAbortThrough(t *testing.T) {
	p := MustNew(testBase)
	h := p.Recover(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	defer func() {
		if v := recover(); v != http.ErrAbortHandler {
			t.Fatalf("recovered %v, want http.ErrAbortHandler", v)
		}
	}()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/x", nil).WithContext(context.Background()))
}
