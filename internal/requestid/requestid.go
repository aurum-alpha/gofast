// Package requestid mints the id that names one inbound request: a UUIDv7,
// made by this service for every request it receives and never read from one.
//
// The id is what ties an error a person is shown to the log line of the
// request that produced it. A caller's own X-Request-Id is ignored: two
// unrelated requests can carry one value, and whoever sends it would steer a
// log query keyed on it.
package requestid

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"time"
)

// Header is the response header the id is echoed in.
const Header = "X-Request-Id"

type contextKey struct{}

// FromContext returns the id [Middleware] put on ctx, or "" where the request
// did not pass through it.
func FromContext(ctx context.Context) string {
	id, _ := ctx.Value(contextKey{}).(string)
	return id
}

// Middleware mints one id per request, echoes it in the response header and
// puts it on the request's context, so every later handler, log line and
// error body of that request reads the same value.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := New()
		w.Header().Set(Header, id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, id)))
	})
}

// New returns a fresh UUIDv7 (RFC 9562 section 5.7) in its lower-case
// canonical form: 48 bits of Unix milliseconds, then random bits, with the
// version and variant set. Ids minted later sort later.
func New() string {
	var b [16]byte
	// crypto/rand.Read never returns an error on a supported platform.
	_, _ = rand.Read(b[6:])
	ms := uint64(time.Now().UnixMilli())
	b[0] = byte(ms >> 40)
	b[1] = byte(ms >> 32)
	b[2] = byte(ms >> 24)
	b[3] = byte(ms >> 16)
	b[4] = byte(ms >> 8)
	b[5] = byte(ms)
	b[6] = b[6]&0x0f | 0x70 // version 7
	b[8] = b[8]&0x3f | 0x80 // RFC 9562 variant

	var out [36]byte
	hex.Encode(out[0:8], b[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], b[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], b[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], b[8:10])
	out[23] = '-'
	hex.Encode(out[24:36], b[10:16])
	return string(out[:])
}
