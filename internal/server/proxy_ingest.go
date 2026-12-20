package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/j27-aurum/gofast/internal/health"
	"github.com/j27-aurum/gofast/internal/model"
	"github.com/j27-aurum/gofast/internal/provider"
	"github.com/j27-aurum/gofast/internal/proxyactivity"
)

const proxyIngestMaxBytes = 1 << 20

type proxyIngestEnvelope struct {
	SchemaVersion int                     `json:"schema_version"`
	ProxyID       string                  `json:"proxy_id"`
	SentAt        time.Time               `json:"sent_at"`
	Events        []proxyIngestEvent      `json:"events"`
	Snapshot      *proxyactivity.Snapshot `json:"snapshot"`
}

type proxyIngestEvent struct {
	Kind       string         `json:"kind"`
	At         time.Time      `json:"at"`
	Provider   string         `json:"provider"`
	ChannelID  string         `json:"channel_id"`
	Reason     string         `json:"reason"`
	Message    string         `json:"message"`
	Status     int            `json:"status"`
	DurationMS int64          `json:"duration_ms"`
	Bytes      int64          `json:"bytes"`
	Attrs      map[string]any `json:"attrs"`
}

// ProxyEventsHandler serves POST /api/proxy/events (server-to-server from FASTProxy).
// After glass ingest, mapped events feed the health FSM (source=playback).
// emitter and reg may be nil (tests / glass-only).
func ProxyEventsHandler(store *proxyactivity.Store, emitter *health.Emitter, reg *provider.Registry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			problems.MethodNotAllowed(w, r, http.MethodPost)
			return
		}
		if store == nil {
			unavailable(w, r, "the proxy activity store")
			return
		}
		var env proxyIngestEnvelope
		if !readJSON(w, r, proxyIngestMaxBytes, &env) {
			return
		}
		events := make([]proxyactivity.Event, 0, len(env.Events))
		for _, e := range env.Events {
			var attrs json.RawMessage
			if len(e.Attrs) > 0 {
				attrs, _ = json.Marshal(e.Attrs)
			}
			events = append(events, proxyactivity.Event{
				Kind: e.Kind, At: e.At, Provider: e.Provider, ChannelID: e.ChannelID,
				Reason: e.Reason, Message: e.Message, Status: e.Status,
				DurationMS: e.DurationMS, Bytes: e.Bytes, Attrs: attrs,
			})
		}
		if err := store.IngestBatch(env.ProxyID, events, env.Snapshot); err != nil {
			problems.Internal(w, r, "storing the proxy's events", err)
			return
		}
		applyPlaybackHealth(r, emitter, reg, events)
		w.WriteHeader(http.StatusNoContent)
	}
}

func applyPlaybackHealth(r *http.Request, emitter *health.Emitter, reg *provider.Registry, events []proxyactivity.Event) {
	if emitter == nil {
		return
	}
	for _, e := range events {
		if e.Provider == "" || e.ChannelID == "" {
			continue
		}
		check, ok := health.HealthCheckFromProxyEvent(e.Kind, e.Reason, e.Message, e.Status, e.DurationMS, e.At)
		if !ok {
			continue
		}
		pid := model.ProviderID(e.Provider)
		next, err := emitter.EmitCheck(r.Context(), pid, e.ChannelID, check)
		if err != nil {
			slog.Warn("proxy playback health",
				"err", err, "provider", e.Provider, "channel_id", e.ChannelID, "kind", e.Kind)
			continue
		}
		if reg == nil {
			continue
		}
		feed, ok := reg.Feed(pid)
		if !ok {
			continue
		}
		feed.UpdateChannelHealth(e.ChannelID, next)
	}
}

// ProxyStatusHandler serves GET /api/proxy/status for the Status UI glass.
func ProxyStatusHandler(store *proxyactivity.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			problems.MethodNotAllowed(w, r, http.MethodGet)
			return
		}
		if store == nil {
			unavailable(w, r, "the proxy activity store")
			return
		}
		st, err := store.StatusView()
		if err != nil {
			problems.Internal(w, r, "reading the proxy's status", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(st)
	}
}

// ProxyEventsQueryHandler serves GET /api/proxy/events for the Proxy tab.
// Query: kind, provider, failures=1, limit (default 100, max 2000).
func ProxyEventsQueryHandler(store *proxyactivity.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			problems.MethodNotAllowed(w, r, http.MethodGet)
			return
		}
		if store == nil {
			unavailable(w, r, "the proxy activity store")
			return
		}
		q := proxyactivity.Query{
			Kind:     strings.TrimSpace(r.URL.Query().Get("kind")),
			Provider: strings.TrimSpace(r.URL.Query().Get("provider")),
		}
		if f := r.URL.Query().Get("failures"); f == "1" || strings.EqualFold(f, "true") {
			q.FailuresOnly = true
		}
		limit, ok := queryLimit(w, r)
		if !ok {
			return
		}
		q.Limit = limit
		events, err := store.QueryEvents(q)
		if err != nil {
			problems.Internal(w, r, "reading the proxy's events", err)
			return
		}
		if events == nil {
			events = []proxyactivity.Event{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"events": events})
	}
}
