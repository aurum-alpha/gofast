package requestid_test

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/j27-aurum/gofast/internal/requestid"
)

var uuidV7 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestNewIsAUUIDv7(t *testing.T) {
	before := time.Now().UnixMilli()
	id := requestid.New()
	after := time.Now().UnixMilli()
	if !uuidV7.MatchString(id) {
		t.Fatalf("%q is not a lower-case UUIDv7", id)
	}
	var ms int64
	for _, c := range id[0:8] + id[9:13] {
		ms <<= 4
		switch {
		case c >= '0' && c <= '9':
			ms |= int64(c - '0')
		default:
			ms |= int64(c-'a') + 10
		}
	}
	if ms < before || ms > after {
		t.Fatalf("timestamp %d outside [%d, %d]", ms, before, after)
	}
	if other := requestid.New(); other == id {
		t.Fatalf("two ids are equal: %s", id)
	}
}

func TestMiddlewareMintsOneIDPerRequest(t *testing.T) {
	var seen []string
	h := requestid.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, requestid.FromContext(r.Context()))
	}))

	first := httptest.NewRecorder()
	h.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/", nil))
	second := httptest.NewRecorder()
	h.ServeHTTP(second, httptest.NewRequest(http.MethodGet, "/", nil))

	if len(seen) != 2 || seen[0] == seen[1] {
		t.Fatalf("want two different ids, got %v", seen)
	}
	for i, rec := range []*httptest.ResponseRecorder{first, second} {
		if got := rec.Header().Get(requestid.Header); got != seen[i] || !uuidV7.MatchString(got) {
			t.Fatalf("response %d: header %q, context %q", i, got, seen[i])
		}
	}
}

// A caller's own id is a value the caller chose, so it is never adopted.
func TestMiddlewareIgnoresACallersID(t *testing.T) {
	const sent = "01923e8a-7f4e-7cc3-9a2b-3f8d2c1b0a99"
	var got string
	h := requestid.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = requestid.FromContext(r.Context())
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(requestid.Header, sent)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if got == sent || rec.Header().Get(requestid.Header) == sent {
		t.Fatalf("adopted the caller's id %q", sent)
	}
}

func TestFromContextWithoutMiddleware(t *testing.T) {
	if id := requestid.FromContext(httptest.NewRequest(http.MethodGet, "/", nil).Context()); id != "" {
		t.Fatalf("want empty, got %q", id)
	}
}
