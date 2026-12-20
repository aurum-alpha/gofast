package problem

import "net/http"

// Slug is the last segment of a problem type and the short form of the code:
// what a person quotes and a log line shows. The full type is the product's
// base, a slash and the slug.
type Slug string

// The types pinned for every product that answers them: one slug, one status
// and one title wherever it appears. They are not repeated in this service's
// declaration.
const (
	// InternalError: the service failed in a way the caller cannot repair.
	// The detail never carries the failure's own text; the request id finds
	// it in the log.
	InternalError Slug = "internal-error"
	// InvalidRequest: the request was understood and one or more of its
	// inputs were refused. The document's errors name each one.
	InvalidRequest Slug = "invalid-request"
	// MalformedBody: the request body could not be read as the JSON the
	// endpoint takes.
	MalformedBody Slug = "malformed-body"
)

// The types of this service's own, declared in problem-type-declaration.json.
// Each exists because a caller handles it differently from another failure
// with the same status.
const (
	// ChannelAbsent: the channel is known but no longer in its provider's
	// catalog, so it cannot be changed.
	ChannelAbsent Slug = "channel-absent"
	// ConfigReadOnly: the config file cannot be written, so nothing was
	// saved. Retrying does not help until the file is writable.
	ConfigReadOnly Slug = "config-read-only"
	// CrossOriginRequest: a browser sent a changing request from another
	// origin than the one the service was reached at.
	CrossOriginRequest Slug = "cross-origin-request"
	// MailNotSent: an ops-report mail was not sent; the detail carries what
	// the mail settings or the SMTP server said.
	MailNotSent Slug = "mail-not-sent"
	// RefreshInProgress: the provider is already refreshing, so another
	// refresh was not started.
	RefreshInProgress Slug = "refresh-in-progress"
	// ResourceNotFound: the route exists and the provider, channel or
	// report it names does not. An unrouted path is about:blank instead.
	ResourceNotFound Slug = "resource-not-found"
	// StaleRevision: the config changed after the revision the request
	// carries was read. Reading again and retrying can succeed.
	StaleRevision Slug = "stale-revision"
)

// class is what every occurrence of a type shares.
type class struct {
	status int
	title  string
	pinned bool
}

var classes = map[Slug]class{
	InternalError:  {status: http.StatusInternalServerError, title: "Internal error", pinned: true},
	InvalidRequest: {status: http.StatusUnprocessableEntity, title: "Invalid request", pinned: true},
	MalformedBody:  {status: http.StatusBadRequest, title: "Malformed body", pinned: true},

	ChannelAbsent:      {status: http.StatusConflict, title: "Channel absent"},
	ConfigReadOnly:     {status: http.StatusForbidden, title: "Config file is read-only"},
	CrossOriginRequest: {status: http.StatusForbidden, title: "Cross-origin request refused"},
	MailNotSent:        {status: http.StatusBadGateway, title: "Mail not sent"},
	RefreshInProgress:  {status: http.StatusConflict, title: "Refresh in progress"},
	ResourceNotFound:   {status: http.StatusNotFound, title: "Resource not found"},
	StaleRevision:      {status: http.StatusConflict, title: "Stale revision"},
}

// blankTitles are the statuses this service answers as about:blank, each with
// its status phrase. They are spelled out because the runtime's phrase for 413
// is the older "Request Entity Too Large", and a second phrase is a second
// title for one type.
var blankTitles = map[int]string{
	http.StatusNotFound:              "Not Found",
	http.StatusMethodNotAllowed:      "Method Not Allowed",
	http.StatusRequestEntityTooLarge: "Content Too Large",
	http.StatusServiceUnavailable:    "Service Unavailable",
}

// Known reports whether s is a type this service answers.
func (s Slug) Known() bool {
	_, ok := classes[s]
	return ok
}

// Pinned reports whether s is pinned for every product, and so is absent from
// this service's own declaration.
func (s Slug) Pinned() bool { return classes[s].pinned }

// Status returns the one HTTP status the type answers with, or 0 for a slug
// this service does not answer.
func (s Slug) Status() int { return classes[s].status }

// String returns the slug as it appears at the end of the type.
func (s Slug) String() string { return string(s) }

// Title returns the title every occurrence of the type carries, or "" for a
// slug this service does not answer.
func (s Slug) Title() string { return classes[s].title }

// Slugs returns every slug this service answers, pinned ones included.
func Slugs() []Slug {
	out := make([]Slug, 0, len(classes))
	for s := range classes {
		out = append(out, s)
	}
	return out
}
