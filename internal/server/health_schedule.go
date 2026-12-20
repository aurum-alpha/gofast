package server

import (
	"encoding/json"
	"net/http"

	"github.com/j27-aurum/gofast/internal/health"
)

// HealthScheduleHandler serves GET /api/health/schedule (global Health L1/L2 next/last).
func HealthScheduleHandler(sched *health.Scheduler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			problems.MethodNotAllowed(w, r, http.MethodGet)
			return
		}
		if sched == nil {
			unavailable(w, r, "the health scheduler")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(sched.Snapshot())
	}
}
