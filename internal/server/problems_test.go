package server

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/j27-aurum/gofast/internal/channelattr"
	"github.com/j27-aurum/gofast/internal/clientaccess"
	"github.com/j27-aurum/gofast/internal/config"
	"github.com/j27-aurum/gofast/internal/model"
	"github.com/j27-aurum/gofast/internal/opsreport"
	"github.com/j27-aurum/gofast/internal/problem"
	"github.com/j27-aurum/gofast/internal/requestid"
)

// dumpEnv names a directory. When it is set, every distinct error answer this
// package's tests produce is written there as one JSON file, so the answers
// can be validated against a schema this repository does not hold.
const dumpEnv = "GOFAST_PROBLEM_DUMP"

// answers collects every problem document any test in this package produces.
var answers = &collector{}

type collector struct {
	mu   sync.Mutex
	docs []problem.Document
}

func (c *collector) observe(doc problem.Document) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.docs = append(c.docs, doc)
}

func (c *collector) last() problem.Document {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.docs[len(c.docs)-1]
}

func (c *collector) all() []problem.Document {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]problem.Document(nil), c.docs...)
}

// TestMain holds every error answer the package's tests produce, whichever
// test produced it, to the profile and to the declaration. A handler test
// that only checks a status still has its body checked here.
func TestMain(m *testing.M) {
	problems = problems.Observed(answers.observe)
	code := m.Run()

	docs := answers.all()
	declared, err := readDeclaration()
	if err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
	var faults []string
	for _, doc := range docs {
		for _, fault := range checkDocument(doc, declared) {
			faults = append(faults, fmt.Sprintf("%s %s: %s", doc.Type, doc.Instance, fault))
		}
	}
	// A whole run answers every type the service has, so the dump below
	// holds an example of each. A filtered run (-run) proves nothing here.
	if flag.Lookup("test.run").Value.String() == "" && code == 0 {
		faults = append(faults, unanswered(docs)...)
	}
	if len(faults) > 0 {
		sort.Strings(faults)
		fmt.Fprintln(os.Stderr, "FAIL: error answers off the profile or the declaration:")
		for _, fault := range faults {
			fmt.Fprintln(os.Stderr, "  "+fault)
		}
		code = 1
	}
	if dir := os.Getenv(dumpEnv); dir != "" {
		if err := dump(dir, docs); err != nil {
			fmt.Fprintln(os.Stderr, "FAIL: dumping the error answers:", err)
			code = 1
		}
	}
	os.Exit(code)
}

type declaredType struct {
	Status  int    `json:"status"`
	Title   string `json:"title"`
	Retired bool   `json:"retired"`
}

func readDeclaration() (map[string]declaredType, error) {
	data, err := os.ReadFile(filepath.Join("..", "..", "problem-type-declaration.json"))
	if err != nil {
		return nil, fmt.Errorf("reading the declaration: %w", err)
	}
	var d struct {
		Types map[string]declaredType `json:"types"`
	}
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, fmt.Errorf("parsing the declaration: %w", err)
	}
	return d.Types, nil
}

// The two tables below state the fleet's register as this service uses it.
// They are written out apart from the code under test.
var (
	pinnedTypes = map[string]declaredType{
		"internal-error":  {Status: 500, Title: "Internal error"},
		"invalid-request": {Status: 422, Title: "Invalid request"},
		"malformed-body":  {Status: 400, Title: "Malformed body"},
	}
	blankStatuses = map[int]string{
		404: "Not Found",
		405: "Method Not Allowed",
		413: "Content Too Large",
		503: "Service Unavailable",
	}
	knownRules = map[problem.Rule]bool{
		problem.RuleFormat: true, problem.RuleInvalid: true, problem.RuleReadOnly: true, problem.RuleRequired: true,
	}
	requestIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	// internals are marks of a Go error or a stack trace, which a detail
	// never carries.
	internals = []string{"goroutine ", ".go:", "panic:", "runtime error", "sql:", "sqlite", ".config-candidate-", "0x", "json:", "yaml: unmarshal errors:\n"}
)

// checkDocument returns what is wrong with one answer, or nothing.
func checkDocument(doc problem.Document, declared map[string]declaredType) []string {
	var faults []string
	fault := func(format string, a ...any) { faults = append(faults, fmt.Sprintf(format, a...)) }

	switch {
	case doc.Type == problem.AboutBlank:
		title, ok := blankStatuses[doc.Status]
		if !ok {
			fault("about:blank with status %d, which has a class of its own", doc.Status)
		} else if doc.Title != title {
			fault("about:blank %d titled %q, want %q", doc.Status, doc.Title, title)
		}
	case strings.HasPrefix(doc.Type, ProblemTypeBase+"/"):
		slug := strings.TrimPrefix(doc.Type, ProblemTypeBase+"/")
		want, ok := pinnedTypes[slug]
		if !ok {
			want, ok = declared[slug]
		}
		switch {
		case !ok:
			fault("type is neither pinned nor declared")
		case want.Retired:
			fault("type is declared retired")
		case doc.Status != want.Status || doc.Title != want.Title:
			fault("answered %d %q, declared %d %q", doc.Status, doc.Title, want.Status, want.Title)
		}
	default:
		fault("type is not about:blank and not under %s", ProblemTypeBase)
	}

	if strings.TrimSpace(doc.Detail) == "" {
		fault("empty detail")
	}
	for _, mark := range internals {
		if strings.Contains(doc.Detail, mark) {
			fault("detail carries %q: %q", mark, doc.Detail)
		}
	}
	if !requestIDPattern.MatchString(doc.RequestID) {
		fault("request_id %q is not a UUIDv7", doc.RequestID)
	}
	if !strings.HasPrefix(doc.Instance, "/") {
		fault("instance %q is not the request's path", doc.Instance)
	}

	invalid := doc.Type == ProblemTypeBase+"/invalid-request"
	if invalid && len(doc.Errors) == 0 {
		fault("invalid-request with no errors")
	}
	if !invalid && len(doc.Errors) > 0 {
		fault("errors on a type that does not carry it")
	}
	for i, e := range doc.Errors {
		if e.Field == "" || e.Message == "" || !knownRules[e.Rule] {
			fault("errors[%d] = %+v", i, e)
		}
	}
	return faults
}

// unanswered names each type and about:blank status no test produced.
func unanswered(docs []problem.Document) []string {
	seenTypes := map[string]bool{}
	seenBlank := map[int]bool{}
	for _, doc := range docs {
		seenTypes[doc.Type] = true
		if doc.Type == problem.AboutBlank {
			seenBlank[doc.Status] = true
		}
	}
	var missing []string
	for _, slug := range problem.Slugs() {
		if !seenTypes[problems.Type(slug)] {
			missing = append(missing, fmt.Sprintf("no test answers %s", slug))
		}
	}
	for status := range blankStatuses {
		if !seenBlank[status] {
			missing = append(missing, fmt.Sprintf("no test answers about:blank %d", status))
		}
	}
	return missing
}

// dump writes each distinct answer to dir. Two answers are one when they
// differ only in the request id.
func dump(dir string, docs []problem.Document) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	seen := map[string]bool{}
	n := 0
	for _, doc := range docs {
		keyed := doc
		keyed.RequestID = ""
		key, err := json.Marshal(keyed)
		if err != nil {
			return err
		}
		if seen[string(key)] {
			continue
		}
		seen[string(key)] = true
		body, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return err
		}
		name := fmt.Sprintf("blank-%d", doc.Status)
		if doc.Type != problem.AboutBlank {
			name = doc.Type[strings.LastIndex(doc.Type, "/")+1:]
		}
		n++
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%03d-%s.json", n, name)), append(body, '\n'), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// wireProblem decodes the answer a recorder holds and checks what only the
// wire shows: the media type, the status line against the status member, the
// request id header, and that the body is the document the writer served.
func wireProblem(t *testing.T, rec *httptest.ResponseRecorder) problem.Document {
	t.Helper()
	if got := rec.Header().Get("Content-Type"); got != problem.MediaType {
		t.Fatalf("Content-Type = %q, want %s; body %s", got, problem.MediaType, rec.Body.String())
	}
	var doc problem.Document
	dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("body is not a problem document: %v\n%s", err, rec.Body.String())
	}
	if doc.Status != rec.Code {
		t.Fatalf("status member %d, HTTP status %d", doc.Status, rec.Code)
	}
	if got := rec.Header().Get(requestid.Header); got != doc.RequestID {
		t.Fatalf("%s header %q, request_id %q", requestid.Header, got, doc.RequestID)
	}
	served, err := json.Marshal(answers.last())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.TrimSpace(rec.Body.Bytes()), served) {
		t.Fatalf("the body is not the document served:\n body   %s\n served %s", rec.Body.String(), served)
	}
	return doc
}

// request builds a request with its path values set, as the mux would.
func request(method, target, body string, pathValues ...string) *http.Request {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, target, reader)
	for i := 0; i+1 < len(pathValues); i += 2 {
		r.SetPathValue(pathValues[i], pathValues[i+1])
	}
	return r
}

func crossOrigin(r *http.Request) *http.Request {
	r.Header.Set("Origin", "http://elsewhere.example")
	return r
}

// One failure from every route family, and every type and about:blank status
// the service answers, each checked on the wire.
func TestEveryRouteFamilyAnswersAProblemDocument(t *testing.T) {
	quietLogs(t)

	store := newConfigStore(t, configTestYAML)
	revision := store.Revision()
	channel := model.Channel{Provider: model.ProviderLG, ID: "ch1", NormalizedID: "ch1", Name: "One", StreamURL: "https://example.test/a.m3u8"}
	reg := emitTestRegistry(t, channel)
	gone := channel
	gone.Presence = channelattr.PresenceAbsent
	regGone := emitTestRegistry(t, gone)

	pathless := config.NewStore("")
	if err := pathless.Load(); err != nil {
		t.Fatal(err)
	}

	closedAttrs, err := channelattr.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := closedAttrs.Close(); err != nil {
		t.Fatal(err)
	}

	reports := &opsreport.Scheduler{DataDir: t.TempDir()}
	oversized := `{"revision":"` + strings.Repeat("a", 1<<20) + `"}`
	lgChannel := []string{"provider", "lg", "normalizedId", "ch1"}
	noChannel := []string{"provider", "lg", "normalizedId", "nope"}

	base := ProblemTypeBase + "/"
	for _, tc := range []struct {
		name    string
		handler http.Handler
		request *http.Request
		status  int
		typ     string
		check   func(*testing.T, *httptest.ResponseRecorder, problem.Document)
	}{
		// about:blank: the status is the whole story.
		{"status, wrong method", StatusHandler(nil), request(http.MethodPost, "/api/status", ""), 405, problem.AboutBlank,
			func(t *testing.T, rec *httptest.ResponseRecorder, _ problem.Document) {
				if got := rec.Header().Get("Allow"); got != http.MethodGet {
					t.Fatalf("Allow = %q", got)
				}
			}},
		{"probe, wrong method", HealthzHandler(nil), request(http.MethodPost, "/healthz", ""), 405, problem.AboutBlank, nil},
		{"metrics, no registry", MetricsHandler(nil), request(http.MethodGet, "/metrics", ""), 503, problem.AboutBlank, nil},
		{"health schedule, no scheduler", HealthScheduleHandler(nil), request(http.MethodGet, "/api/health/schedule", ""), 503, problem.AboutBlank, nil},
		{"health probe, no prober", ChannelHealthProbeHandler(reg, nil), request(http.MethodPost, "/api/channels/lg/ch1/health/probe", "", lgChannel...), 503, problem.AboutBlank, nil},
		{"presence summary, no store", PresenceSummaryHandler(nil), request(http.MethodGet, "/api/presence/summary", ""), 503, problem.AboutBlank, nil},
		{"proxy status, no store", ProxyStatusHandler(nil), request(http.MethodGet, "/api/proxy/status", ""), 503, problem.AboutBlank, nil},
		{"proxy events, no store", ProxyEventsHandler(nil, nil, nil), request(http.MethodPost, "/api/proxy/events", "{}"), 503, problem.AboutBlank, nil},
		{"ops report, no scheduler", OpsReportScheduleHandler(nil), request(http.MethodGet, "/api/ops-report/schedule", ""), 503, problem.AboutBlank, nil},
		{"config, body over the bound", ConfigSaveHandler(store, nil, nil), request(http.MethodPut, "/api/config", oversized), 413, problem.AboutBlank, nil},

		// The pinned types.
		{"config, malformed body", ConfigSaveHandler(store, nil, nil), request(http.MethodPut, "/api/config", `{"ops":`), 400, base + "malformed-body", nil},
		{"groups, malformed body", GroupsSaveHandler(store, nil, reg), request(http.MethodPut, "/api/groups", `[]`), 400, base + "malformed-body", nil},
		{"categories, empty body", CategoriesSaveHandler(store, nil, reg), request(http.MethodPut, "/api/categories", ""), 400, base + "malformed-body", nil},
		{"dedupes, malformed body", DedupesApplyHandler(store, reg), request(http.MethodPut, "/api/dedupes/apply", `nope`), 400, base + "malformed-body", nil},
		{"config, no ops", ConfigSaveHandler(store, nil, nil), request(http.MethodPut, "/api/config", `{"ops":[]}`), 422, base + "invalid-request",
			wantFieldError("ops", problem.RuleRequired)},
		{"config, restart-only setting", ConfigSaveHandler(store, nil, nil), request(http.MethodPut, "/api/config", `{"ops":[{"path":"listen","value":":9"}]}`), 422, base + "invalid-request",
			wantFieldError("listen", problem.RuleReadOnly)},
		{"config, invalid candidate", ConfigSaveHandler(store, nil, nil), request(http.MethodPut, "/api/config", `{"ops":[{"path":"timeouts.http_client","value":"soon"}]}`), 422, base + "invalid-request",
			wantFieldError("timeouts.http_client", problem.RuleInvalid)},
		{"groups, duplicate name", GroupsSaveHandler(store, nil, reg), request(http.MethodPut, "/api/groups", `{"merges":[{"name":"a"},{"name":"A"}]}`), 422, base + "invalid-request",
			wantFieldError("merges", problem.RuleInvalid)},
		{"categories, empty name", CategoriesSaveHandler(store, nil, reg), request(http.MethodPut, "/api/categories", `{"merges":[{"name":" "}]}`), 422, base + "invalid-request",
			wantFieldError("merges", problem.RuleInvalid)},
		{"dedupes, action without id", DedupesApplyHandler(store, reg), request(http.MethodPut, "/api/dedupes/apply", `{"actions":[{"provider":"lg"}]}`), 422, base + "invalid-request",
			wantFieldError("actions", problem.RuleInvalid)},
		{"emit, negative number", ChannelEmitSaveHandler(store, reg), request(http.MethodPut, "/api/channels/lg/ch1/emit", `{"emit":{"number":-1}}`, lgChannel...), 422, base + "invalid-request",
			wantFieldError("emit", problem.RuleInvalid)},
		{"programmes, from not a time", ChannelProgrammesHandler(reg), request(http.MethodGet, "/api/channels/lg/ch1/programmes?from=tuesday", "", lgChannel...), 422, base + "invalid-request",
			wantFieldError("from", problem.RuleFormat)},
		{"programmes, window inverted", ChannelProgrammesHandler(reg), request(http.MethodGet, "/api/channels/lg/ch1/programmes?from=2026-01-02T00:00:00Z&to=2026-01-01T00:00:00Z", "", lgChannel...), 422, base + "invalid-request",
			wantFieldError("from", problem.RuleInvalid)},
		{"client access, limit not a number", ClientAccessHandler(mustAccessStore(t)), request(http.MethodGet, "/api/client-access?limit=many", ""), 422, base + "invalid-request",
			wantFieldError("limit", problem.RuleFormat)},
		{"client access, status not offered", ClientAccessHandler(mustAccessStore(t)), request(http.MethodGet, "/api/client-access?status=500", ""), 422, base + "invalid-request",
			wantFieldError("status", problem.RuleInvalid)},
		{"presence summary, store closed", PresenceSummaryHandler(closedAttrs), request(http.MethodGet, "/api/presence/summary", ""), 500, base + "internal-error", nil},
		{"reports, store unreadable", OpsReportArchivesHandler(&opsreport.Scheduler{DataDir: notADirectory(t)}), request(http.MethodGet, "/api/ops-report/archives", ""), 500, base + "internal-error", nil},

		// The service's own types.
		{"provider, unknown", ProviderDetailHandler(reg), request(http.MethodGet, "/api/providers/nope", "", "id", "nope"), 404, base + "resource-not-found", nil},
		{"channel, unknown", ChannelHandler(reg, nil), request(http.MethodGet, "/api/channels/lg/nope", "", noChannel...), 404, base + "resource-not-found", nil},
		{"channel emit, unknown", ChannelEmitHandler(store, reg, nil), request(http.MethodGet, "/api/channels/lg/nope/emit", "", noChannel...), 404, base + "resource-not-found", nil},
		{"programmes, unknown channel", ChannelProgrammesHandler(reg), request(http.MethodGet, "/api/channels/lg/nope/programmes", "", noChannel...), 404, base + "resource-not-found", nil},
		{"proxy origin, unknown channel", ProxyOriginHandler(reg), request(http.MethodGet, "/api/proxy/origin/lg/nope", "", noChannel...), 404, base + "resource-not-found", nil},
		{"guide, unknown provider", GuideProviderXML(reg), request(http.MethodGet, "/api/guide/nope.xml", "", "file", "nope.xml"), 404, base + "resource-not-found", nil},
		{"guide, not an xml file", GuideProviderXML(reg), request(http.MethodGet, "/api/guide/lg.json", "", "file", "lg.json"), 404, base + "resource-not-found", nil},
		{"report, unknown", OpsReportArchiveHandler(reports), request(http.MethodGet, "/api/ops-report/archives/20260101T000000Z", "", "id", "20260101T000000Z"), 404, base + "resource-not-found", nil},
		{"report resend, unknown", OpsReportResendHandler(reports), request(http.MethodPost, "/api/ops-report/archives/20260101T000000Z/resend", "", "id", "20260101T000000Z"), 404, base + "resource-not-found", nil},
		{"test mail, mail not configured", OpsReportTestSMTPHandler(reports), request(http.MethodPost, "/api/ops-report/test-smtp", ""), 502, base + "mail-not-sent", nil},
		{"preview mail, mail not configured", OpsReportSendPreviewHandler(reports), request(http.MethodPost, "/api/ops-report/send-preview", ""), 502, base + "mail-not-sent", nil},
		{"config, cross-origin", ConfigSaveHandler(store, nil, nil), crossOrigin(request(http.MethodPut, "/api/config", `{"ops":[]}`)), 403, base + "cross-origin-request", nil},
		{"test mail, cross-origin", OpsReportTestSMTPHandler(reports), crossOrigin(request(http.MethodPost, "/api/ops-report/test-smtp", "")), 403, base + "cross-origin-request", nil},
		{"config, stale revision", ConfigSaveHandler(store, nil, nil), request(http.MethodPut, "/api/config", `{"revision":"`+strings.Repeat("0", len(revision))+`","ops":[{"path":"cache_logos","value":false}]}`), 409, base + "stale-revision", nil},
		{"config, no writable file", ConfigSaveHandler(pathless, nil, nil), request(http.MethodPut, "/api/config", `{"ops":[{"path":"cache_logos","value":false}]}`), 403, base + "config-read-only", nil},
		{"groups, no writable file", GroupsSaveHandler(pathless, nil, reg), request(http.MethodPut, "/api/groups", `{"enabled":true,"merges":[{"name":"News","members":["News"]}]}`), 403, base + "config-read-only", nil},
		{"emit, channel absent", ChannelEmitSaveHandler(store, regGone), request(http.MethodPut, "/api/channels/lg/ch1/emit", `{"emit":{"name":"x"}}`, lgChannel...), 409, base + "channel-absent", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.handler.ServeHTTP(rec, tc.request)
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d; body %s", rec.Code, tc.status, rec.Body.String())
			}
			doc := wireProblem(t, rec)
			if doc.Type != tc.typ {
				t.Fatalf("type %q, want %q", doc.Type, tc.typ)
			}
			if doc.Instance != tc.request.URL.EscapedPath() {
				t.Fatalf("instance %q, want %q", doc.Instance, tc.request.URL.EscapedPath())
			}
			declared, err := readDeclaration()
			if err != nil {
				t.Fatal(err)
			}
			for _, fault := range checkDocument(doc, declared) {
				t.Error(fault)
			}
			if tc.check != nil {
				tc.check(t, rec, doc)
			}
		})
	}
}

func wantFieldError(field string, rule problem.Rule) func(*testing.T, *httptest.ResponseRecorder, problem.Document) {
	return func(t *testing.T, _ *httptest.ResponseRecorder, doc problem.Document) {
		t.Helper()
		if len(doc.Errors) != 1 || doc.Errors[0].Field != field || doc.Errors[0].Rule != rule {
			t.Fatalf("errors = %+v, want one for %s by %s", doc.Errors, field, rule)
		}
		if doc.Errors[0].Message == "" {
			t.Fatal("the entry has no message")
		}
	}
}

// The checks TestMain runs after every test are only worth their name if they
// fail on a bad document.
func TestCheckDocumentFailsOnWhatItGuards(t *testing.T) {
	declared, err := readDeclaration()
	if err != nil {
		t.Fatal(err)
	}
	good := problem.Document{
		Type: ProblemTypeBase + "/stale-revision", Title: "Stale revision", Status: 409,
		Detail: "read it again", Instance: "/api/config", RequestID: requestid.New(),
	}
	if faults := checkDocument(good, declared); len(faults) != 0 {
		t.Fatalf("a good document fails: %v", faults)
	}
	for name, spoil := range map[string]func(*problem.Document){
		"undeclared type":        func(d *problem.Document) { d.Type = ProblemTypeBase + "/made-up" },
		"another product's base": func(d *problem.Document) { d.Type = "https://errors.example.test/other/stale-revision" },
		"wrong status":           func(d *problem.Document) { d.Status = 400 },
		"wrong title":            func(d *problem.Document) { d.Title = "Conflict" },
		"blank with a class":     func(d *problem.Document) { d.Type, d.Title, d.Status = problem.AboutBlank, "Conflict", 409 },
		"blank 500": func(d *problem.Document) {
			d.Type, d.Title, d.Status = problem.AboutBlank, "Internal Server Error", 500
		},
		"empty detail":         func(d *problem.Document) { d.Detail = " " },
		"stack trace":          func(d *problem.Document) { d.Detail = "goroutine 1 [running]:" },
		"source location":      func(d *problem.Document) { d.Detail = "failed at store.go:42" },
		"caller's request id":  func(d *problem.Document) { d.RequestID = "abc" },
		"uuid of another kind": func(d *problem.Document) { d.RequestID = "f47ac10b-58cc-4372-a567-0e02b2c3d479" },
		"errors where not carried": func(d *problem.Document) {
			d.Errors = []problem.FieldError{{Field: "a", Rule: problem.RuleInvalid, Message: "m"}}
		},
		"invalid-request without errors": func(d *problem.Document) {
			d.Type, d.Title, d.Status = ProblemTypeBase+"/invalid-request", "Invalid request", 422
		},
		"an unknown rule": func(d *problem.Document) {
			d.Type, d.Title, d.Status = ProblemTypeBase+"/invalid-request", "Invalid request", 422
			d.Errors = []problem.FieldError{{Field: "a", Rule: "whatever", Message: "m"}}
		},
	} {
		doc := good
		spoil(&doc)
		if faults := checkDocument(doc, declared); len(faults) == 0 {
			t.Errorf("%s: the check passed %+v", name, doc)
		}
	}
}

// A decoder's own words name Go types and a parser's position in its terms.
// What the caller reads is about their body.
func TestAMalformedBodyIsDescribedInTermsOfTheBody(t *testing.T) {
	store := newConfigStore(t, configTestYAML)
	h := ConfigSaveHandler(store, nil, nil)
	for name, body := range map[string]string{
		"empty":           "",
		"cut short":       `{"ops":[`,
		"not json":        `ops: []`,
		"wrong type":      `{"ops":"all of them"}`,
		"wrong top level": `[1,2]`,
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, request(http.MethodPut, "/api/config", body))
			doc := wireProblem(t, rec)
			if doc.Type != ProblemTypeBase+"/malformed-body" || rec.Code != http.StatusBadRequest {
				t.Fatalf("%d %s", rec.Code, doc.Type)
			}
			for _, word := range []string{"json:", "Go ", "struct", "server.", "unmarshal"} {
				if strings.Contains(doc.Detail, word) {
					t.Fatalf("detail speaks of the decoder (%q): %q", word, doc.Detail)
				}
			}
		})
	}
}

// The mux the service registers: API routes, the fallback under /api/, and a
// catch-all page at "/".
func apiMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{}")) })
	mux.HandleFunc("GET /api/config", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{}")) })
	mux.HandleFunc("PUT /api/config", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{}")) })
	mux.HandleFunc("POST /api/providers/{id}/refresh", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	mux.HandleFunc("GET /api/broken", func(http.ResponseWriter, *http.Request) { panic("nil map") })
	mux.Handle("/api/", APIFallback(mux))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html>"))
	}))
	return mux
}

func TestAnUnroutedAPIPathIsNotFoundAndNotThePage(t *testing.T) {
	mux := apiMux()
	for _, target := range []string{"/api/nope", "/api/", "/api/providers/lg/nope", "/api/status/extra"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status %d, body %s", target, rec.Code, rec.Body.String())
		}
		doc := wireProblem(t, rec)
		if doc.Type != problem.AboutBlank || doc.Title != "Not Found" {
			t.Fatalf("%s: %+v", target, doc)
		}
	}
}

func TestARoutedAPIPathRefusesAnotherMethodWithAllow(t *testing.T) {
	mux := apiMux()
	for _, tc := range []struct{ method, target, allow string }{
		{http.MethodDelete, "/api/config", "GET, HEAD, PUT"},
		{http.MethodPost, "/api/status", "GET, HEAD"},
		{http.MethodGet, "/api/providers/lg/refresh", "POST"},
		{http.MethodOptions, "/api/status", "GET, HEAD"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.target, nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s: status %d", tc.method, tc.target, rec.Code)
		}
		doc := wireProblem(t, rec)
		if doc.Type != problem.AboutBlank || doc.Title != "Method Not Allowed" {
			t.Fatalf("%s %s: %+v", tc.method, tc.target, doc)
		}
		if got := rec.Header().Get("Allow"); got != tc.allow {
			t.Fatalf("%s %s: Allow = %q, want %q", tc.method, tc.target, got, tc.allow)
		}
	}
}

func TestTheFallbackLeavesRoutedPathsAndThePageAlone(t *testing.T) {
	mux := apiMux()
	for target, want := range map[string]string{
		"/api/status": "{}",
		"/":           "<!doctype html>",
		"/channels":   "<!doctype html>",
		"/apiary":     "<!doctype html>",
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Fatalf("%s: %d %q", target, rec.Code, rec.Body.String())
		}
	}
}

// Through the assembled server: one id per request on the header, the body
// and the access log line, and a panic answered as a problem document.
func TestTheServerNamesEachRequestOnceEverywhere(t *testing.T) {
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	s := &Server{Routes: func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{}")) })
		mux.HandleFunc("GET /api/broken", func(http.ResponseWriter, *http.Request) { panic("nil map") })
		mux.Handle("/api/", APIFallback(mux))
	}}
	h := s.Handler()

	ok := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.Header.Set(requestid.Header, "chosen-by-the-caller")
	h.ServeHTTP(ok, req)
	okID := ok.Header().Get(requestid.Header)
	if ok.Code != http.StatusOK || !requestIDPattern.MatchString(okID) {
		t.Fatalf("a success: %d, %s %q", ok.Code, requestid.Header, okID)
	}

	missing := httptest.NewRecorder()
	h.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/api/nope", nil))
	doc := wireProblem(t, missing)
	if doc.RequestID == okID {
		t.Fatal("two requests share one id")
	}

	broken := httptest.NewRecorder()
	h.ServeHTTP(broken, httptest.NewRequest(http.MethodGet, "/api/broken", nil))
	if broken.Code != http.StatusInternalServerError {
		t.Fatalf("a panic: status %d", broken.Code)
	}
	panicked := wireProblem(t, broken)
	if panicked.Type != ProblemTypeBase+"/internal-error" || strings.Contains(broken.Body.String(), "nil map") {
		t.Fatalf("a panic: %s", broken.Body.String())
	}

	lines := logged.String()
	for _, id := range []string{okID, doc.RequestID, panicked.RequestID} {
		if !strings.Contains(lines, "request_id="+id) {
			t.Fatalf("no log line carries request_id=%s:\n%s", id, lines)
		}
	}
	if strings.Contains(lines, "chosen-by-the-caller") {
		t.Fatal("the caller's own id reached the log")
	}
}

func TestAValidationReasonDropsThePackagePrefixes(t *testing.T) {
	err := fmt.Errorf("%w: %s", config.ErrInvalid, "config: proxy_all requires proxy_base_url")
	if got := validationReason(err); got != "proxy_all requires proxy_base_url" {
		t.Fatalf("validationReason = %q", got)
	}
}

func quietLogs(t *testing.T) {
	t.Helper()
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
}

// notADirectory returns a path under a regular file, so reading it as a
// directory fails with something other than "does not exist".
func notADirectory(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

func mustAccessStore(t *testing.T) *clientaccess.Store {
	t.Helper()
	store, err := clientaccess.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}
