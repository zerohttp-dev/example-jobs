package handlers

import (
	"context"
	"errors"
	"net/http"

	zh "go.zerohttp.dev/zerohttp/v2"
	"go.zerohttp.dev/zerohttp/v2/openapi"

	jobservice "go.zerohttp.dev/example-jobs/internal/jobs"
	"go.zerohttp.dev/example-jobs/internal/models"
	"go.zerohttp.dev/example-jobs/internal/store"
)

// Jobs is the job service the handlers depend on. It is an interface so tests
// can use a fake without Redis.
type Jobs interface {
	Ping(ctx context.Context) error
	Create(ctx context.Context, name string, steps, failAt int) (store.Job, error)
	Get(ctx context.Context, id string) (store.Job, error)
	List(ctx context.Context, limit int) ([]store.Job, error)
	Cancel(ctx context.Context, id string) (store.Job, error)
	Stream(w http.ResponseWriter, r *http.Request, id string) error
}

// JobHandler serves the job endpoints.
type JobHandler struct {
	Jobs Jobs

	// DefaultSteps is the number of pipeline steps used when a create request
	// omits steps.
	DefaultSteps int
}

// NewJobHandler returns a job handler backed by jobs. defaultSteps is used
// when a create request omits steps.
func NewJobHandler(jobs Jobs, defaultSteps int) *JobHandler {
	return &JobHandler{Jobs: jobs, DefaultSteps: defaultSteps}
}

// List returns jobs.
func (h *JobHandler) List(w http.ResponseWriter, r *http.Request, req *models.JobsListRequest) (*models.JobsListResponse, error) {
	limit := 0
	if req.Limit != nil {
		limit = *req.Limit
	}

	records, err := h.Jobs.List(r.Context(), limit)
	if err != nil {
		return nil, err
	}

	out := make([]models.JobResponse, len(records))
	for i, record := range records {
		out[i] = models.JobFromStore(record).Response()
	}
	return &models.JobsListResponse{Jobs: out}, nil
}

// Create starts a job.
func (h *JobHandler) Create(w http.ResponseWriter, r *http.Request, req *models.JobCreateRequest) (*models.JobResponse, error) {
	steps := h.DefaultSteps
	if req.Steps != nil {
		steps = *req.Steps
	}
	failAt := 0
	if req.FailAt != nil {
		failAt = *req.FailAt
	}
	if failAt > steps {
		return nil, zh.NewProblemDetail(http.StatusBadRequest, "fail_at cannot be greater than steps.")
	}

	record, err := h.Jobs.Create(r.Context(), req.Name, steps, failAt)
	if err != nil {
		return nil, err
	}
	resp := models.JobFromStore(record).Response()
	return &resp, nil
}

// Get returns a single job.
func (h *JobHandler) Get(w http.ResponseWriter, r *http.Request, req *models.JobPathRequest) (*models.JobResponse, error) {
	record, err := h.Jobs.Get(r.Context(), req.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, jobNotFound()
		}
		return nil, err
	}
	resp := models.JobFromStore(record).Response()
	return &resp, nil
}

// Cancel requests cancellation of a running job.
func (h *JobHandler) Cancel(w http.ResponseWriter, r *http.Request, req *models.JobPathRequest) (*models.JobResponse, error) {
	record, err := h.Jobs.Cancel(r.Context(), req.ID)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			return nil, jobNotFound()
		case errors.Is(err, jobservice.ErrFinished):
			return nil, zh.NewProblemDetail(http.StatusConflict, "Job already finished.")
		default:
			return nil, err
		}
	}
	resp := models.JobFromStore(record).Response()
	return &resp, nil
}

// Stream forwards the SSE request to the job service.
func (h *JobHandler) Stream(w http.ResponseWriter, r *http.Request) error {
	if err := h.Jobs.Stream(w, r, zh.Param(r, "id")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return jobNotFound()
		}
		return err
	}
	return nil
}

// RegisterRoutes registers the JSON endpoints.
func (h *JobHandler) RegisterRoutes(api zh.Router) {
	api.GET("/api/jobs", openapi.Handler[models.JobsListRequest, models.JobsListResponse](
		openapi.Endpoint{
			OperationID: "listJobs",
			Summary:     "List jobs",
			Tags:        []string{"jobs"},
		},
		h.List,
	))

	api.POST("/api/jobs", openapi.Handler[models.JobCreateRequest, models.JobResponse](
		openapi.Endpoint{
			OperationID: "createJob",
			Summary:     "Start a simulated pipeline job",
			Tags:        []string{"jobs"},
			Status:      http.StatusCreated,
		},
		h.Create,
	))

	api.GET("/api/jobs/{id}", openapi.Handler[models.JobPathRequest, models.JobResponse](
		openapi.Endpoint{
			OperationID: "getJob",
			Summary:     "Get a job",
			Tags:        []string{"jobs"},
		},
		h.Get,
	))

	api.POST("/api/jobs/{id}/cancel", openapi.Handler[models.JobPathRequest, models.JobResponse](
		openapi.Endpoint{
			OperationID: "cancelJob",
			Summary:     "Cancel a job",
			Tags:        []string{"jobs"},
			Status:      http.StatusAccepted,
		},
		h.Cancel,
	))
}

// RegisterStreamRoute registers the SSE endpoint outside the OpenAPI document.
func (h *JobHandler) RegisterStreamRoute(api zh.Router) {
	api.GET("/api/jobs/{id}/events", zh.HandlerFunc(h.Stream))
}

func jobNotFound() error {
	return zh.NewProblemDetail(http.StatusNotFound, "Job not found.")
}
