package problem

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"runtime/debug"
	"strings"

	"github.com/j27-aurum/gofast/internal/requestid"
)

// basePattern is what a problem type holds before its slug: an absolute https
// URI with a lower-case host and no query, fragment or trailing slash.
var basePattern = regexp.MustCompile(`^https://[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]+)?(/[A-Za-z0-9._~-]+)*$`)

// Writer is the one place an error answer is written. It holds the base every
// type of the product starts with; a Writer is immutable once made.
type Writer struct {
	base    string
	observe func(Document)
}

// New returns a Writer whose types start with base. There is no default base:
// it names the product that answers and is part of every code. A missing or
// malformed base is an error that says what is wrong with it.
func New(base string) (*Writer, error) {
	if base == "" {
		return nil, errors.New("problem: no type base: a problem type is the product's base, a slash and a slug, and there is no default base")
	}
	if !basePattern.MatchString(base) {
		return nil, fmt.Errorf("problem: the type base %q is not an absolute https URI with a lower-case host and no query, fragment or trailing slash, such as https://example.com/problems", base)
	}
	return &Writer{base: base}, nil
}

// MustNew is New for a base that is a constant of the program: it panics on
// the error, so a wrong base stops the process at start.
func MustNew(base string) *Writer {
	w, err := New(base)
	if err != nil {
		panic(err)
	}
	return w
}

// Blank answers a status whose code is the whole story as about:blank, with
// the status phrase as the title. Only the statuses in blankTitles are
// answered this way; any other has a class and goes through Write.
func (p *Writer) Blank(w http.ResponseWriter, r *http.Request, status int, detail string) {
	title, ok := blankTitles[status]
	if !ok {
		p.Internal(w, r, "answering the request", fmt.Errorf("problem: status %d is not answered as about:blank", status))
		return
	}
	p.serve(w, r, Document{Type: AboutBlank, Title: title, Status: status, Detail: detail})
}

// Internal answers a failure the caller cannot repair. err goes to the log
// with the request id and never to the caller: its text can hold a file path
// or another internal. doing says what the service was doing, as a gerund
// phrase ("reading the cache inventory"), and is what the detail names.
func (p *Writer) Internal(w http.ResponseWriter, r *http.Request, doing string, err error) {
	slog.Error("request failed",
		"request_id", p.requestID(w, r),
		"method", r.Method,
		"path", r.URL.Path,
		"doing", doing,
		"err", err,
	)
	p.serve(w, r, Document{
		Type:   p.Type(InternalError),
		Title:  InternalError.Title(),
		Status: InternalError.Status(),
		Detail: doing + " failed; the request id names the failure in the service log",
	})
}

// Invalid answers a request whose inputs were refused, one entry per refused
// field. With one entry the detail is that entry's message; with several it
// counts them, and the entries carry the specifics.
func (p *Writer) Invalid(w http.ResponseWriter, r *http.Request, first FieldError, more ...FieldError) {
	errs := append([]FieldError{first}, more...)
	detail := first.Message
	if len(errs) > 1 {
		detail = fmt.Sprintf("%d fields were refused", len(errs))
	}
	p.serve(w, r, Document{
		Type:   p.Type(InvalidRequest),
		Title:  InvalidRequest.Title(),
		Status: InvalidRequest.Status(),
		Detail: detail,
		Errors: errs,
	})
}

// MethodNotAllowed answers a method the path does not serve, naming the ones
// it does in the Allow header, which RFC 9110 requires on a 405.
func (p *Writer) MethodNotAllowed(w http.ResponseWriter, r *http.Request, allow ...string) {
	allowed := strings.Join(allow, ", ")
	w.Header().Set("Allow", allowed)
	p.Blank(w, r, http.StatusMethodNotAllowed,
		fmt.Sprintf("%s is not served at %s; it serves %s", r.Method, r.URL.Path, allowed))
}

// Observed returns a copy of the Writer that hands fn every document just
// before it is served. Tests use it to hold every answer to the profile and
// to the declaration.
func (p *Writer) Observed(fn func(Document)) *Writer {
	return &Writer{base: p.base, observe: fn}
}

// Recover answers a handler's panic as an internal error, so the one failure
// nobody wrote a branch for still reaches the caller as a problem document
// with a request id. Where the response has already begun the panic is only
// logged: a second status cannot be sent.
func (p *Writer) Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tw := &trackingWriter{ResponseWriter: w}
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v)
			}
			err := fmt.Errorf("panic: %v\n%s", v, debug.Stack())
			if tw.wrote {
				slog.Error("request panicked after the response began",
					"request_id", p.requestID(w, r), "method", r.Method, "path", r.URL.Path, "err", err)
				return
			}
			p.Internal(w, r, "handling the request", err)
		}()
		next.ServeHTTP(tw, r)
	})
}

// Type returns the type URI of slug under the Writer's base.
func (p *Writer) Type(slug Slug) string {
	return p.base + "/" + slug.String()
}

// Write answers one of the types this service answers, with the status and
// title that type always carries. detail is this occurrence's reason.
// InvalidRequest goes through Invalid, which carries the refused fields.
func (p *Writer) Write(w http.ResponseWriter, r *http.Request, slug Slug, detail string) {
	if !slug.Known() || slug == InvalidRequest {
		p.Internal(w, r, "answering the request", fmt.Errorf("problem: %q is not a type Write answers", slug))
		return
	}
	p.serve(w, r, Document{Type: p.Type(slug), Title: slug.Title(), Status: slug.Status(), Detail: detail})
}

// requestID returns the id of the request: the one the request-id middleware
// minted, or the one this response already echoes, or a fresh one where
// neither exists, so a document always carries the member. It is never read
// from the request.
func (p *Writer) requestID(w http.ResponseWriter, r *http.Request) string {
	if id := requestid.FromContext(r.Context()); id != "" {
		return id
	}
	if id := w.Header().Get(requestid.Header); id != "" {
		return id
	}
	id := requestid.New()
	w.Header().Set(requestid.Header, id)
	return id
}

// serve is the single write: it completes the document, encodes it before
// anything reaches the wire, and sets the headers every error answer carries.
func (p *Writer) serve(w http.ResponseWriter, r *http.Request, doc Document) {
	doc.RequestID = p.requestID(w, r)
	doc.Instance = r.URL.EscapedPath()
	if p.observe != nil {
		p.observe(doc)
	}
	body, err := json.Marshal(doc)
	if err != nil {
		// A Document holds only strings and an int, so this cannot happen;
		// answer the status alone rather than half a body.
		slog.Error("encoding a problem document", "request_id", doc.RequestID, "err", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", MediaType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	if h.Get(requestid.Header) == "" {
		h.Set(requestid.Header, doc.RequestID)
	}
	w.WriteHeader(doc.Status)
	_, _ = w.Write(body)
}
