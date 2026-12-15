package models

import (
	"time"

	"go.zerohttp.dev/example-jobs/internal/store"
)

// Job is the internal representation of a pipeline job.
type Job struct {
	ID          string
	Name        string
	Status      string
	Steps       int
	CurrentStep int
	Error       string
	CreatedAt   time.Time
	StartedAt   *time.Time
	FinishedAt  *time.Time
}

// JobResponse is the JSON response body for a pipeline job.
type JobResponse struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Status      string     `json:"status"`
	Steps       int        `json:"steps"`
	CurrentStep int        `json:"current_step"`
	Error       string     `json:"error,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
}

// JobCreateRequest is the body of POST /api/jobs.
type JobCreateRequest struct {
	Name   string `json:"name" validate:"required,min=1,max=80"`
	Steps  *int   `json:"steps" validate:"omitempty,min=1,max=20"`
	FailAt *int   `json:"fail_at" validate:"omitempty,min=1,max=20"`
}

// JobPathRequest is the request for routes addressing a single job.
type JobPathRequest struct {
	ID string `path:"id" validate:"required"`
}

// JobsListRequest is the query for GET /api/jobs.
type JobsListRequest struct {
	Limit *int `query:"limit" validate:"min=1,max=100"`
}

// JobsListResponse is the body of GET /api/jobs.
type JobsListResponse struct {
	Jobs []JobResponse `json:"jobs"`
}

// JobFromStore adapts a stored job to the API model.
func JobFromStore(j store.Job) Job {
	return Job{
		ID:          j.ID,
		Name:        j.Name,
		Status:      string(j.Status),
		Steps:       j.Steps,
		CurrentStep: j.CurrentStep,
		Error:       j.Error,
		CreatedAt:   j.CreatedAt,
		StartedAt:   j.StartedAt,
		FinishedAt:  j.FinishedAt,
	}
}

// Response converts the model to its JSON response body.
func (j Job) Response() JobResponse {
	return JobResponse{
		ID:          j.ID,
		Name:        j.Name,
		Status:      j.Status,
		Steps:       j.Steps,
		CurrentStep: j.CurrentStep,
		Error:       j.Error,
		CreatedAt:   j.CreatedAt,
		StartedAt:   j.StartedAt,
		FinishedAt:  j.FinishedAt,
	}
}
