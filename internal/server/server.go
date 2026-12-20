package server

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/j27-aurum/gofast/internal/requestid"
)

// Server is the HTTP process for fastgen/fastproxy: listen address, route
// registration, request logging, and graceful shutdown.
type Server struct {
	Addr    string
	Healthz http.HandlerFunc         // optional; defaults to HealthzHandler(nil)
	Routes  func(mux *http.ServeMux) // optional; called after /healthz is registered
}

// Handler returns the HTTP handler for this server. Every request gets a
// request id before anything else runs, so the log line, the X-Request-Id
// response header and an error body all name the same request.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	healthz := s.Healthz
	if healthz == nil {
		healthz = HealthzHandler(nil)
	}
	mux.HandleFunc("GET /healthz", healthz)
	if s.Routes != nil {
		s.Routes(mux)
	}
	return requestid.Middleware(WithRequestLog(recoverAPI(mux)))
}

// WithRequestLog logs method, path, and duration for each request, with the
// request id where the request carries one.
func WithRequestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		attrs := []any{
			"method", r.Method,
			"path", r.URL.Path,
			"duration", time.Since(start),
		}
		if id := requestid.FromContext(r.Context()); id != "" {
			attrs = append(attrs, "request_id", id)
		}
		slog.Info("request", attrs...)
	})
}

// Run listens until ctx is cancelled, then shuts down gracefully.
func (s *Server) Run(ctx context.Context) error {
	srv := &http.Server{
		Addr:    s.Addr,
		Handler: s.Handler(),
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", s.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return err
		}
		if err := <-errCh; err != nil {
			return err
		}
		return nil
	case err := <-errCh:
		return err
	}
}
