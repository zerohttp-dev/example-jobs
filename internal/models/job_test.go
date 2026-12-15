package models

import (
	"encoding/json"
	"testing"
	"time"

	"go.zerohttp.dev/example-jobs/internal/store"
)

func TestJobFromStore(t *testing.T) {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	started := created.Add(time.Minute)
	finished := started.Add(time.Minute)
	stored := store.Job{
		ID:          "job_1",
		Name:        "build",
		Status:      store.StatusSucceeded,
		Steps:       3,
		CurrentStep: 3,
		CreatedAt:   created,
		StartedAt:   &started,
		FinishedAt:  &finished,
	}

	got := JobFromStore(stored)
	if got.ID != stored.ID || got.Name != stored.Name {
		t.Fatalf("JobFromStore identity = %+v, want ID %q and name %q", got, stored.ID, stored.Name)
	}
	if got.Status != string(stored.Status) {
		t.Fatalf("JobFromStore status = %q, want %q", got.Status, stored.Status)
	}
	if got.Steps != stored.Steps || got.CurrentStep != stored.CurrentStep {
		t.Fatalf("JobFromStore steps = %d/%d, want %d/%d", got.Steps, got.CurrentStep, stored.Steps, stored.CurrentStep)
	}
	if got.StartedAt != &started || got.FinishedAt != &finished {
		t.Fatalf("JobFromStore timestamps = %v/%v, want %v/%v", got.StartedAt, got.FinishedAt, started, finished)
	}
}

func TestJobResponse(t *testing.T) {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	started := created.Add(time.Minute)
	finished := started.Add(time.Minute)
	model := Job{
		ID:          "job_1",
		Name:        "build",
		Status:      "failed",
		Steps:       3,
		CurrentStep: 2,
		Error:       "step 2 failed",
		CreatedAt:   created,
		StartedAt:   &started,
		FinishedAt:  &finished,
	}

	resp := model.Response()
	if resp != JobResponse(model) {
		t.Fatalf("Response() = %+v, want %+v", resp, JobResponse(model))
	}

	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}

	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	for _, key := range []string{
		"id", "name", "status", "steps", "current_step", "error",
		"created_at", "started_at", "finished_at",
	} {
		if _, ok := body[key]; !ok {
			t.Errorf("JSON body is missing %q: %s", key, raw)
		}
	}
	if _, ok := body["CurrentStep"]; ok {
		t.Errorf("JSON body uses Go field names: %s", raw)
	}
}
