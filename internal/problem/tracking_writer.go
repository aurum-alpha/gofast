package problem

import "net/http"

// trackingWriter records whether the response has begun, which is all Recover
// needs to know before it answers.
type trackingWriter struct {
	http.ResponseWriter
	wrote bool
}

// Unwrap lets http.ResponseController reach the writer underneath.
func (t *trackingWriter) Unwrap() http.ResponseWriter { return t.ResponseWriter }

func (t *trackingWriter) Write(b []byte) (int, error) {
	t.wrote = true
	return t.ResponseWriter.Write(b)
}

func (t *trackingWriter) WriteHeader(status int) {
	t.wrote = true
	t.ResponseWriter.WriteHeader(status)
}
