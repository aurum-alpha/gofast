package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/j27-aurum/gofast/internal/config"
	"github.com/j27-aurum/gofast/internal/problem"
)

// ProblemTypeBase is the base of every problem type this product answers: a
// type is this base, a slash and a slug. It is the product's own, the same in
// every deployment, and it is not configuration: the base is part of every
// code a caller branches on.
const ProblemTypeBase = "https://errors.aurumalpha.com/gofast"

// problems is the one writer every API handler answers a failure through.
var problems = problem.MustNew(ProblemTypeBase)

// apiPrefix is the subtree the JSON API lives under.
const apiPrefix = "/api/"

// apiMethods are the methods APIFallback asks the mux about, in the order the
// Allow header lists them.
var apiMethods = []string{
	http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete,
}

// APIFallback returns the handler for the /api/ paths no route matches.
// Register it on mux at "/api/": a catch-all at "/" (the UI) otherwise takes
// them and answers a page. A path another method routes to answers 405 with
// Allow; any other answers 404. Both are about:blank, because the status is
// the whole story.
func APIFallback(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var allowed []string
		for _, method := range apiMethods {
			probe := r.Clone(r.Context())
			probe.Method = method
			if _, pattern := mux.Handler(probe); pattern != "" && pattern != apiPrefix {
				allowed = append(allowed, method)
			}
		}
		if len(allowed) > 0 {
			problems.MethodNotAllowed(w, r, allowed...)
			return
		}
		problems.Blank(w, r, http.StatusNotFound, fmt.Sprintf("no route matches %s %s", r.Method, r.URL.Path))
	})
}

// recoverAPI answers a panic under /api/ as a problem document. The media
// routes outside it are left to net/http: their bodies stream, and their
// format is not this API's.
func recoverAPI(next http.Handler) http.Handler {
	recovered := problems.Recover(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, apiPrefix) {
			recovered.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// invalid answers one refused input.
func invalid(w http.ResponseWriter, r *http.Request, field string, rule problem.Rule, message string) {
	problems.Invalid(w, r, problem.FieldError{Field: field, Rule: rule, Message: message})
}

// notFound answers a routed path that names a provider, channel or report
// that does not exist.
func notFound(w http.ResponseWriter, r *http.Request, detail string) {
	problems.Write(w, r, problem.ResourceNotFound, detail)
}

// queryLimit reads the optional limit query parameter: 0 when absent. It
// answers the failure itself and reports false when the value is not a
// non-negative integer.
func queryLimit(w http.ResponseWriter, r *http.Request) (int, bool) {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return 0, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		invalid(w, r, "limit", problem.RuleFormat, fmt.Sprintf("limit must be a non-negative integer, got %q", raw))
		return 0, false
	}
	return n, true
}

// readJSON decodes the request body into v. A positive limit bounds the body
// in bytes. It answers the failure itself and reports false: 413 for a body
// over the bound, malformed-body for one that is not the JSON v takes.
func readJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	if limit > 0 {
		r.Body = http.MaxBytesReader(w, r.Body, limit)
	}
	err := json.NewDecoder(r.Body).Decode(v)
	if err == nil {
		return true
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		problems.Blank(w, r, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("the body is over the bound of %d bytes", tooLarge.Limit))
		return false
	}
	problems.Write(w, r, problem.MalformedBody, malformedReason(err))
	return false
}

// malformedReason says what is wrong with a body in terms of the body, not of
// the decoder: a decoding error's own text names Go types.
func malformedReason(err error) string {
	var syntax *json.SyntaxError
	var mistyped *json.UnmarshalTypeError
	switch {
	case errors.Is(err, io.EOF):
		return "the body is empty; this endpoint takes a JSON object"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "the body ends before its JSON is complete"
	case errors.As(err, &syntax):
		return fmt.Sprintf("the body is not valid JSON at byte %d", syntax.Offset)
	case errors.As(err, &mistyped):
		return fmt.Sprintf("the body's %q is a JSON %s, which is not what this endpoint takes there", mistyped.Field, mistyped.Value)
	default:
		return "the body could not be read as JSON"
	}
}

// refuseCrossOrigin answers a browser request whose Origin is not the host it
// was sent to, and reports whether it did.
func refuseCrossOrigin(w http.ResponseWriter, r *http.Request) bool {
	if sameOrigin(r) {
		return false
	}
	problems.Write(w, r, problem.CrossOriginRequest, fmt.Sprintf(
		"the request came from origin %q and this service was reached at %q; a change is only accepted from the same origin",
		r.Header.Get("Origin"), r.Host))
	return true
}

// saveFailed answers an error from config.Store.Save. field is the input an
// invalid candidate is reported against.
func saveFailed(w http.ResponseWriter, r *http.Request, err error, field string) {
	switch {
	case errors.Is(err, config.ErrStaleRevision):
		problems.Write(w, r, problem.StaleRevision,
			"the config changed after the revision this request carries was read; read it again and retry")
	case errors.Is(err, config.ErrReadOnly):
		problems.Write(w, r, problem.ConfigReadOnly,
			"the config file is read-only, so nothing was saved; mount /data (or the config path) read-write")
	case errors.Is(err, config.ErrInvalid):
		invalid(w, r, field, problem.RuleInvalid, validationReason(err))
	default:
		problems.Internal(w, r, "saving the config", err)
	}
}

// unavailable answers a route whose part of the service is not running in
// this process. what names that part ("the health scheduler").
func unavailable(w http.ResponseWriter, r *http.Request, what string) {
	problems.Blank(w, r, http.StatusServiceUnavailable, what+" is not running in this process")
}

// validationReason is the text of a config validation failure without the
// package prefixes Go error wrapping put in front of it. The text is this
// service's own statement of which setting broke which rule, which is what a
// caller is owed.
func validationReason(err error) string {
	reason := err.Error()
	for _, prefix := range []string{config.ErrInvalid.Error() + ": ", "config: "} {
		reason = strings.TrimPrefix(reason, prefix)
	}
	return reason
}

// unknownChannel answers a path naming a channel the provider does not have.
func unknownChannel(w http.ResponseWriter, r *http.Request, providerID, normalizedID string) {
	notFound(w, r, fmt.Sprintf("provider %q has no channel %q", providerID, normalizedID))
}

// unknownProvider answers a path naming a provider that is not running here:
// one this build does not have, or one that is disabled.
func unknownProvider(w http.ResponseWriter, r *http.Request, providerID string) {
	notFound(w, r, fmt.Sprintf("no enabled provider has the id %q", providerID))
}

// errConfigNotLoaded is logged when a handler finds no config in the store.
// The service loads one before it serves, so a caller can do nothing about it.
var errConfigNotLoaded = errors.New("config store holds no config")
