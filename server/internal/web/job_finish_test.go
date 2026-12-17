package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

func TestStartJobFinish(t *testing.T) {
	h := &ImportHandler{jobTracker: NewJobTracker()}
	run := func(body func(send func(string, map[string]interface{}))) *Job {
		stream, _ := startImportStream(httptest.NewRecorder(), httptest.NewRequest("POST", "/", nil))
		defer stream.close()
		id, send, finish := h.startJob(stream, JobTypeReprocessAll, "all", "")
		func() {
			defer func() { recover() }()
			defer finish()
			body(send)
		}()
		job, _ := h.jobTracker.GetJob(id)
		return job
	}

	if j := run(func(send func(string, map[string]interface{})) { send("complete", nil) }); j.Status != JobStatusCompleted {
		t.Errorf("success: got %s", j.Status)
	}
	if j := run(func(send func(string, map[string]interface{})) {
		send("error", map[string]interface{}{"error": "cancelled"})
	}); j.Status != JobStatusFailed || j.Error != "cancelled" {
		t.Errorf("error event: got %s %q", j.Status, j.Error)
	}
	if j := run(func(func(string, map[string]interface{})) { panic("boom") }); j.Status != JobStatusFailed || j.Error != "panic: boom" ||
		j.Events[len(j.Events)-1].Type != "error" {
		t.Errorf("panic: got %s %q, events %v", j.Status, j.Error, j.Events)
	}
}

// La reprise rejoue l'historique, suit le job en cours et se ferme après l'événement final.
func TestStreamJobEvents_ReplaysThenFollowsToTerminal(t *testing.T) {
	h := &ImportHandler{jobTracker: NewJobTracker()}
	id := h.jobTracker.CreateJob(JobTypeImport, "Catan", "catan")
	h.jobTracker.AddEvent(id, "start", map[string]interface{}{"game": "Catan"})
	go func() {
		time.Sleep(1500 * time.Millisecond)
		h.jobTracker.AddEvent(id, "progress", map[string]interface{}{"current": 3, "total": 9})
		h.jobTracker.AddEvent(id, "complete", map[string]interface{}{"sections": 9})
		h.jobTracker.CompleteJob(id, true, "")
	}()

	r := httptest.NewRequest("GET", "/api/admin/jobs/"+id+"/stream", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", id)
	r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
	w := httptest.NewRecorder()
	h.StreamJobEvents(w, r) // retourne seulement après "complete"

	body := w.Body.String()
	var types []string
	for _, line := range strings.Split(body, "\n") {
		if rest, ok := strings.CutPrefix(line, "data: "); ok {
			var evt map[string]interface{}
			if err := json.Unmarshal([]byte(rest), &evt); err != nil {
				t.Fatalf("événement illisible %q : %v", rest, err)
			}
			types = append(types, evt["type"].(string))
		}
	}
	if got := strings.Join(types, ","); got != "start,progress,complete" {
		t.Errorf("événements : %s", got)
	}
}
