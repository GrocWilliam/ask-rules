package web

import (
	"net/http/httptest"
	"testing"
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
	if j := run(func(func(string, map[string]interface{})) { panic("boom") }); j.Status != JobStatusFailed || j.Error != "panic: boom" {
		t.Errorf("panic: got %s %q", j.Status, j.Error)
	}
}
