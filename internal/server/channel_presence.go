package server

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/j27-aurum/gofast/internal/channelattr"
	"github.com/j27-aurum/gofast/internal/model"
	"github.com/j27-aurum/gofast/internal/provider"
)

type presenceHistoryResponse struct {
	Events []channelattr.HistoryEvent `json:"events"`
}

// ChannelPresenceHistoryHandler serves GET .../presence/history.
// Works for live and absent (ghost) channels when presence history exists.
func ChannelPresenceHistoryHandler(reg *provider.Registry, attrs *channelattr.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			problems.MethodNotAllowed(w, r, http.MethodGet)
			return
		}
		if attrs == nil {
			unavailable(w, r, "the channel attribute store")
			return
		}
		providerID := model.ProviderID(r.PathValue("provider"))
		normalizedID := r.PathValue("normalizedId")
		if _, ok := findChannelOrGhost(reg, attrs, string(providerID), normalizedID); !ok {
			unknownChannel(w, r, string(providerID), normalizedID)
			return
		}
		limit, ok := queryLimit(w, r)
		if !ok {
			return
		}
		events, err := attrs.History(r.Context(), providerID, normalizedID, channelattr.KindPresence, limit)
		if err != nil {
			problems.Internal(w, r, "reading the channel's presence history", err)
			return
		}
		if events == nil {
			events = []channelattr.HistoryEvent{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(presenceHistoryResponse{Events: events})
	}
}

// PresenceSummaryHandler serves GET /api/presence/summary for Status rollups.
func PresenceSummaryHandler(attrs *channelattr.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			problems.MethodNotAllowed(w, r, http.MethodGet)
			return
		}
		if attrs == nil {
			unavailable(w, r, "the channel attribute store")
			return
		}
		sum, err := attrs.SummarizePresence(r.Context(), time.Now().UTC())
		if err != nil {
			problems.Internal(w, r, "summarizing channel presence", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(sum)
	}
}
