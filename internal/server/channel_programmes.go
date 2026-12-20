package server

import (
	"encoding/json"
	"net/http"
	"sort"
	"time"

	"github.com/j27-aurum/gofast/internal/model"
	"github.com/j27-aurum/gofast/internal/problem"
	"github.com/j27-aurum/gofast/internal/provider"
)

type channelProgrammesResponse struct {
	Programmes []model.Programme `json:"programmes"`
}

// ChannelProgrammesHandler serves GET .../programmes — in-memory guide rows
// for one channel (diagnostic; includes programmes even when the channel is
// excluded from export).
func ChannelProgrammesHandler(reg *provider.Registry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			problems.MethodNotAllowed(w, r, http.MethodGet)
			return
		}
		providerID := model.ProviderID(r.PathValue("provider"))
		normalizedID := r.PathValue("normalizedId")
		feed, _, ok := lookupChannel(reg, providerID, normalizedID)
		if !ok {
			unknownChannel(w, r, string(providerID), normalizedID)
			return
		}

		now := time.Now().UTC()
		from, to, refused := programmesWindow(r, now)
		if refused != nil {
			problems.Invalid(w, r, *refused)
			return
		}

		out := make([]model.Programme, 0)
		for _, p := range feed.Programmes() {
			if p.ChannelID != normalizedID || !p.IsValid() {
				continue
			}
			if !p.Start.Before(to) || !p.Stop.After(from) {
				continue
			}
			out = append(out, p)
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Start.Equal(out[j].Start) {
				return out[i].Stop.Before(out[j].Stop)
			}
			return out[i].Start.Before(out[j].Start)
		})

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(channelProgrammesResponse{Programmes: out})
	}
}

// programmesWindow reads the from and to query parameters, defaulting to an
// hour back and twelve ahead. refused is the parameter it could not take.
func programmesWindow(r *http.Request, now time.Time) (from, to time.Time, refused *problem.FieldError) {
	from = now.Add(-1 * time.Hour)
	to = now.Add(12 * time.Hour)
	for _, bound := range []struct {
		field string
		at    *time.Time
	}{{"from", &from}, {"to", &to}} {
		raw := r.URL.Query().Get(bound.field)
		if raw == "" {
			continue
		}
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return time.Time{}, time.Time{}, &problem.FieldError{
				Field:   bound.field,
				Rule:    problem.RuleFormat,
				Message: bound.field + " must be an RFC 3339 date-time",
			}
		}
		*bound.at = parsed.UTC()
	}
	if !from.Before(to) {
		return time.Time{}, time.Time{}, &problem.FieldError{
			Field:   "from",
			Rule:    problem.RuleInvalid,
			Message: "from must be before to",
		}
	}
	return from, to, nil
}
