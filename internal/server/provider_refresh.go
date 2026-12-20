package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/j27-aurum/gofast/internal/model"
	"github.com/j27-aurum/gofast/internal/problem"
	"github.com/j27-aurum/gofast/internal/refresh"
)

// ProviderRefreshHandler serves POST /api/providers/{id}/refresh — accept an
// on-demand network refresh (fetch → classify → commit → notify) and return 202.
// Concurrent refreshes for the same provider return 409. Unknown/disabled → 404.
func ProviderRefreshHandler(svc *refresh.Service, runCtx context.Context) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			problems.MethodNotAllowed(w, r, http.MethodPost)
			return
		}
		id := model.ProviderID(r.PathValue("id"))
		err := svc.TriggerAsync(runCtx, id)
		if errors.Is(err, refresh.ErrUnknownProvider) {
			unknownProvider(w, r, string(id))
			return
		}
		if errors.Is(err, refresh.ErrRefreshInFlight) {
			problems.Write(w, r, problem.RefreshInProgress,
				fmt.Sprintf("provider %q is already refreshing, so no second refresh was started", id))
			return
		}
		if err != nil {
			problems.Internal(w, r, "starting the provider's refresh", err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}
}
