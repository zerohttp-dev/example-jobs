// Package store persists jobs in Redis so every replica sees the same state.
package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// ErrNotFound is returned when a requested job does not exist.
var ErrNotFound = errors.New("store: not found")

// Status is a job's lifecycle state.
type Status string

const (
	StatusQueued    Status = "queued"
	StatusRunning   Status = "running"
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
	StatusCancelled Status = "cancelled"
)

// Terminal reports whether the status is final.
func (s Status) Terminal() bool {
	return s == StatusSucceeded || s == StatusFailed || s == StatusCancelled
}

// Job is a pipeline run. The Redis Stream holds its event history; this record
// holds its current state.
type Job struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Status      Status     `json:"status"`
	Steps       int        `json:"steps"`
	CurrentStep int        `json:"current_step"`
	Error       string     `json:"error,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
}

const (
	jobKeyPrefix    = "jobs:job:"
	indexKey        = "jobs:index"
	cancelKeyPrefix = "jobs:cancel:"
	cancelTTL       = 24 * time.Hour
)

// Store is the persistence interface the handlers and worker depend on.
type Store interface {
	// Ping reports whether Redis is reachable. It is used by the readiness
	// probe.
	Ping(ctx context.Context) error

	CreateJob(ctx context.Context, job Job) error
	SaveJob(ctx context.Context, job Job) error
	JobByID(ctx context.Context, id string) (Job, error)
	ListJobs(ctx context.Context, limit int) ([]Job, error)

	// RequestCancel marks a job for cancellation. The worker polls this flag
	// between steps, so the request works across replicas.
	RequestCancel(ctx context.Context, id string) error
	// CancelRequested reports whether cancellation was requested.
	CancelRequested(ctx context.Context, id string) (bool, error)
	// ClearCancel removes a cancellation flag after the job reaches a terminal
	// state.
	ClearCancel(ctx context.Context, id string) error
}

// Redis is a Redis-backed Store.
type Redis struct {
	client *redis.Client
}

var _ Store = (*Redis)(nil)

// NewRedis returns a Store backed by client.
func NewRedis(client *redis.Client) *Redis {
	return &Redis{client: client}
}

// Ping reports whether Redis is reachable.
func (s *Redis) Ping(ctx context.Context) error {
	return s.client.Ping(ctx).Err()
}

// CreateJob persists a new job and adds it to the newest-first index.
func (s *Redis) CreateJob(ctx context.Context, job Job) error {
	payload, err := json.Marshal(job)
	if err != nil {
		return fmt.Errorf("store: marshal job: %w", err)
	}

	pipe := s.client.TxPipeline()
	pipe.Set(ctx, jobKey(job.ID), payload, 0)
	pipe.ZAdd(ctx, indexKey, redis.Z{
		Score:  float64(job.CreatedAt.UnixMilli()),
		Member: job.ID,
	})
	_, err = pipe.Exec(ctx)
	if err != nil {
		return fmt.Errorf("store: create job: %w", err)
	}
	return nil
}

// SaveJob replaces a job's current state.
func (s *Redis) SaveJob(ctx context.Context, job Job) error {
	payload, err := json.Marshal(job)
	if err != nil {
		return fmt.Errorf("store: marshal job: %w", err)
	}
	if err := s.client.Set(ctx, jobKey(job.ID), payload, 0).Err(); err != nil {
		return fmt.Errorf("store: save job: %w", err)
	}
	return nil
}

// JobByID returns a job by ID.
func (s *Redis) JobByID(ctx context.Context, id string) (Job, error) {
	payload, err := s.client.Get(ctx, jobKey(id)).Bytes()
	if errors.Is(err, redis.Nil) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, fmt.Errorf("store: get job: %w", err)
	}

	var job Job
	if err := json.Unmarshal(payload, &job); err != nil {
		return Job{}, fmt.Errorf("store: decode job: %w", err)
	}
	return job, nil
}

// ListJobs returns jobs newest first, capped at limit when positive.
func (s *Redis) ListJobs(ctx context.Context, limit int) ([]Job, error) {
	if limit <= 0 {
		limit = 50
	}
	ids, err := s.client.ZRangeArgs(ctx, redis.ZRangeArgs{
		Key:   indexKey,
		Start: 0,
		Stop:  int64(limit - 1),
		Rev:   true,
	}).Result()
	if err != nil {
		return nil, fmt.Errorf("store: list job ids: %w", err)
	}
	if len(ids) == 0 {
		return []Job{}, nil
	}

	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = jobKey(id)
	}
	values, err := s.client.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, fmt.Errorf("store: list jobs: %w", err)
	}

	jobs := make([]Job, 0, len(values))
	for _, value := range values {
		raw, ok := value.(string)
		if !ok {
			continue
		}
		var job Job
		if err := json.Unmarshal([]byte(raw), &job); err != nil {
			return nil, fmt.Errorf("store: decode job: %w", err)
		}
		jobs = append(jobs, job)
	}
	return jobs, nil
}

// RequestCancel marks a job for cancellation.
func (s *Redis) RequestCancel(ctx context.Context, id string) error {
	if err := s.client.Set(ctx, cancelKey(id), "1", cancelTTL).Err(); err != nil {
		return fmt.Errorf("store: request cancel: %w", err)
	}
	return nil
}

// CancelRequested reports whether cancellation was requested.
func (s *Redis) CancelRequested(ctx context.Context, id string) (bool, error) {
	value, err := s.client.Get(ctx, cancelKey(id)).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: check cancel: %w", err)
	}
	return value == "1", nil
}

// ClearCancel removes a cancellation flag.
func (s *Redis) ClearCancel(ctx context.Context, id string) error {
	if err := s.client.Del(ctx, cancelKey(id)).Err(); err != nil {
		return fmt.Errorf("store: clear cancel: %w", err)
	}
	return nil
}

func jobKey(id string) string    { return jobKeyPrefix + id }
func cancelKey(id string) string { return cancelKeyPrefix + id }

// NewID returns a job ID.
func NewID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic("store: crypto/rand unavailable: " + err.Error())
	}
	return "job_" + hex.EncodeToString(b)
}
