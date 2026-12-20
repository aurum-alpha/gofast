package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/j27-aurum/gofast/internal/opsreport"
	"github.com/j27-aurum/gofast/internal/problem"
)

// OpsReportScheduleHandler serves GET /api/ops-report/schedule.
func OpsReportScheduleHandler(sched *opsreport.Scheduler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			problems.MethodNotAllowed(w, r, http.MethodGet)
			return
		}
		if sched == nil {
			unavailable(w, r, "the ops report")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(sched.Snapshot())
	}
}

// OpsReportArchivesHandler serves GET /api/ops-report/archives.
func OpsReportArchivesHandler(sched *opsreport.Scheduler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			problems.MethodNotAllowed(w, r, http.MethodGet)
			return
		}
		if sched == nil {
			unavailable(w, r, "the ops report")
			return
		}
		list, err := sched.ListArchives(50)
		if err != nil {
			problems.Internal(w, r, "listing the stored reports", err)
			return
		}
		if list == nil {
			list = []opsreport.ArchiveMeta{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"archives": list})
	}
}

// OpsReportArchiveHandler serves GET /api/ops-report/archives/{id}.
func OpsReportArchiveHandler(sched *opsreport.Scheduler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			problems.MethodNotAllowed(w, r, http.MethodGet)
			return
		}
		if sched == nil {
			unavailable(w, r, "the ops report")
			return
		}
		id := r.PathValue("id")
		a, err := sched.GetArchive(id)
		if err != nil {
			reportFailed(w, r, id, "reading the stored report", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(a)
	}
}

// OpsReportResendHandler serves POST /api/ops-report/archives/{id}/resend.
func OpsReportResendHandler(sched *opsreport.Scheduler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			problems.MethodNotAllowed(w, r, http.MethodPost)
			return
		}
		if refuseCrossOrigin(w, r) {
			return
		}
		if sched == nil {
			unavailable(w, r, "the ops report")
			return
		}
		if err := sched.Resend(r.Context(), r.PathValue("id")); err != nil {
			reportFailed(w, r, r.PathValue("id"), "sending the stored report again", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	}
}

// OpsReportTestSMTPHandler serves POST /api/ops-report/test-smtp.
func OpsReportTestSMTPHandler(sched *opsreport.Scheduler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			problems.MethodNotAllowed(w, r, http.MethodPost)
			return
		}
		if refuseCrossOrigin(w, r) {
			return
		}
		if sched == nil {
			unavailable(w, r, "the ops report")
			return
		}
		if err := sched.TestSMTP(r.Context()); err != nil {
			reportFailed(w, r, "", "sending the test message", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	}
}

// OpsReportSendPreviewHandler serves POST /api/ops-report/send-preview.
func OpsReportSendPreviewHandler(sched *opsreport.Scheduler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			problems.MethodNotAllowed(w, r, http.MethodPost)
			return
		}
		if refuseCrossOrigin(w, r) {
			return
		}
		if sched == nil {
			unavailable(w, r, "the ops report")
			return
		}
		meta, err := sched.SendPreview(r.Context())
		if err != nil {
			reportFailed(w, r, "", "building and sending the preview report", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(meta)
	}
}

// reportFailed answers an error from the ops report scheduler. A stored
// report that does not exist is the caller's to correct; mail that was not
// sent says why, because the reason is the operator's own SMTP settings or
// their mail server's answer; anything else is this service's failure. id is
// the stored report the request named, empty when it named none.
func reportFailed(w http.ResponseWriter, r *http.Request, id, doing string, err error) {
	var notSent *opsreport.NotSentError
	switch {
	case errors.Is(err, opsreport.ErrArchiveNotFound):
		notFound(w, r, fmt.Sprintf("no stored report has the id %q", id))
	case errors.As(err, &notSent):
		problems.Write(w, r, problem.MailNotSent, notSent.Reason())
	default:
		problems.Internal(w, r, doing, err)
	}
}
