package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/j27-aurum/gofast/internal/channelattr"
	"github.com/j27-aurum/gofast/internal/health"
	"github.com/j27-aurum/gofast/internal/model"
	"github.com/j27-aurum/gofast/internal/provider"
)

type healthHistoryResponse struct {
	Events         []channelattr.HistoryEvent `json:"events"`
	SuccessRate30d *float64                   `json:"success_rate_30d"`
}

type healthProbeResponse struct {
	Check  model.HealthCheck   `json:"check"`
	Health model.ChannelHealth `json:"health"`
}

// ChannelHealthHistoryHandler serves GET .../health/history.
func ChannelHealthHistoryHandler(reg *provider.Registry, attrs *channelattr.Store) http.HandlerFunc {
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
		if _, _, ok := lookupChannel(reg, providerID, normalizedID); !ok {
			// Allow history for absent ghosts that still have attr rows.
			if _, ok := findChannelOrGhost(reg, attrs, string(providerID), normalizedID); !ok {
				unknownChannel(w, r, string(providerID), normalizedID)
				return
			}
		}
		limit, ok := queryLimit(w, r)
		if !ok {
			return
		}
		events, err := attrs.History(r.Context(), providerID, normalizedID, channelattr.KindHealth, limit)
		if err != nil {
			problems.Internal(w, r, "reading the channel's health history", err)
			return
		}
		if events == nil {
			events = []channelattr.HistoryEvent{}
		}
		out := healthHistoryResponse{Events: events}
		if rate, ok := channelattr.SuccessRate(events, time.Now().UTC().Add(-30*24*time.Hour)); ok {
			out.SuccessRate30d = &rate
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}
}

// ChannelHealthProbeHandler serves POST .../health/probe (Health L2 Test now).
func ChannelHealthProbeHandler(reg *provider.Registry, sched *health.Scheduler) http.HandlerFunc {
	return channelHealthProbe(reg, sched, true)
}

// ChannelHealthProbeL1Handler serves POST .../health/probe/l1 (on-demand Health L1).
func ChannelHealthProbeL1Handler(reg *provider.Registry, sched *health.Scheduler) http.HandlerFunc {
	return channelHealthProbe(reg, sched, false)
}

// ChannelHealthProbeL2Handler is a deprecated route-handler alias for Health L1.
func ChannelHealthProbeL2Handler(reg *provider.Registry, sched *health.Scheduler) http.HandlerFunc {
	return ChannelHealthProbeL1Handler(reg, sched)
}

func channelHealthProbe(reg *provider.Registry, sched *health.Scheduler, l2 bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			problems.MethodNotAllowed(w, r, http.MethodPost)
			return
		}
		if sched == nil {
			unavailable(w, r, "the health prober")
			return
		}
		providerID := model.ProviderID(r.PathValue("provider"))
		normalizedID := r.PathValue("normalizedId")
		feed, ch, ok := lookupChannel(reg, providerID, normalizedID)
		if !ok {
			unknownChannel(w, r, string(providerID), normalizedID)
			return
		}
		var (
			check model.HealthCheck
			next  model.ChannelHealth
			err   error
		)
		if l2 {
			check, next, err = sched.ProbeNow(r.Context(), ch)
		} else {
			check, next, err = sched.ProbeL1Now(r.Context(), ch)
		}
		if err != nil {
			switch {
			case errors.Is(err, health.ErrNoProber):
				unavailable(w, r, "the health prober")
			case errors.Is(err, health.ErrNoSegmentProber):
				unavailable(w, r, "the segment prober")
			default:
				problems.Internal(w, r, "recording the probe's result", err)
			}
			return
		}
		feed.UpdateChannelHealth(normalizedID, next)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(healthProbeResponse{Check: check, Health: next})
	}
}

func lookupChannel(reg *provider.Registry, providerID model.ProviderID, normalizedID string) (*provider.Feed, model.Channel, bool) {
	if reg == nil {
		return nil, model.Channel{}, false
	}
	feed, ok := reg.Feed(providerID)
	if !ok {
		return nil, model.Channel{}, false
	}
	for _, ch := range feed.Channels() {
		if ch.NormalizedID == normalizedID {
			return feed, ch, true
		}
	}
	return nil, model.Channel{}, false
}
