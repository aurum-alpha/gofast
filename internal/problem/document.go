package problem

// Document is the problem document: the members RFC 9457 defines, plus the
// request id and, on a validation failure, one entry per refused field.
type Document struct {
	// Type identifies the class of failure. Programs branch on it.
	Type string `json:"type"`
	// Title names the class, the same for every occurrence of a type.
	Title string `json:"title"`
	// Status repeats the HTTP status, so a logged or forwarded body is whole.
	Status int `json:"status"`
	// Detail says what happened this time: which value, which rule, which
	// limit. Never an internal error's text.
	Detail string `json:"detail"`
	// Instance is the path of the request that failed.
	Instance string `json:"instance,omitempty"`
	// RequestID names the request in this service's log.
	RequestID string `json:"request_id"`
	// Errors lists the refused fields of an invalid request.
	Errors []FieldError `json:"errors,omitempty"`
}

// FieldError is one refused input: which field, by which rule, and the words
// for a person. Programs read Field and Rule, never Message.
type FieldError struct {
	Field   string `json:"field"`
	Rule    Rule   `json:"rule"`
	Message string `json:"message"`
}

// Rule is the constraint a refused field broke. Like a [Slug] it is a code a
// caller branches on, so a rule is never renamed and never changes meaning.
type Rule string

const (
	// RuleFormat: the value is not in the form the field takes, such as an
	// integer or an RFC 3339 time.
	RuleFormat Rule = "format"
	// RuleInvalid: the value is well formed and was refused; the message
	// says by what.
	RuleInvalid Rule = "invalid"
	// RuleReadOnly: the field cannot be changed through the API.
	RuleReadOnly Rule = "read_only"
	// RuleRequired: the field is missing or empty.
	RuleRequired Rule = "required"
)

// String returns the rule as it appears on the wire.
func (r Rule) String() string { return string(r) }
