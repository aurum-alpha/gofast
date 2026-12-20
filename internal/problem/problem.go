// Package problem writes every error answer of the API as an RFC 9457 problem
// document, served as application/problem+json.
//
// A failure carries a code a program can branch on: its type, a URI made of
// the product's base, a slash and a [Slug]. The words beside it — title and
// detail — are for a person and are free to change; the type, its status and
// its title's class are not. A type is never renamed, never given another
// status or meaning, and never reused.
//
// The types this service answers are the [Slug] constants. The ones of its own
// are declared in problem-type-declaration.json at the repository root, and
// this package's tests hold the two to each other.
package problem

// MediaType is what a problem document is served as.
const MediaType = "application/problem+json"

// AboutBlank is the type of a problem whose status code is the whole story:
// an unrouted path, a method a path does not serve, a body over the bound, a
// part of the service that is not running. Its title is the status phrase.
const AboutBlank = "about:blank"
