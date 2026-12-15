package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func newTestStore(t *testing.T) *Redis {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return NewRedis(client)
}

func TestJobLifecycle(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	first := Job{
		ID:        NewID(),
		Name:      "first",
		Status:    StatusQueued,
		Steps:     3,
		CreatedAt: base,
	}
	if err := s.CreateJob(ctx, first); err != nil {
		t.Fatalf("CreateJob: %v", err)
	}

	got, err := s.JobByID(ctx, first.ID)
	if err != nil {
		t.Fatalf("JobByID: %v", err)
	}
	if got != first {
		t.Errorf("JobByID = %+v, want %+v", got, first)
	}

	started := base.Add(time.Second)
	first.Status = StatusRunning
	first.CurrentStep = 1
	first.StartedAt = &started
	if err := s.SaveJob(ctx, first); err != nil {
		t.Fatalf("SaveJob: %v", err)
	}
	got, err = s.JobByID(ctx, first.ID)
	if err != nil {
		t.Fatalf("JobByID after save: %v", err)
	}
	if got.Status != StatusRunning || got.CurrentStep != 1 || got.StartedAt == nil {
		t.Errorf("saved job = %+v", got)
	}

	if _, err := s.JobByID(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("JobByID missing = %v, want ErrNotFound", err)
	}
}

func TestListJobsOrderAndLimit(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	ids := make([]string, 3)
	for i := range 3 {
		job := Job{
			ID:        NewID(),
			Name:      "job",
			Status:    StatusQueued,
			Steps:     1,
			CreatedAt: base.Add(time.Duration(i) * time.Millisecond),
		}
		ids[i] = job.ID
		if err := s.CreateJob(ctx, job); err != nil {
			t.Fatalf("CreateJob: %v", err)
		}
	}

	all, err := s.ListJobs(ctx, 0)
	if err != nil {
		t.Fatalf("ListJobs: %v", err)
	}
	if len(all) != 3 || all[0].ID != ids[2] || all[1].ID != ids[1] || all[2].ID != ids[0] {
		t.Errorf("ListJobs order = %+v, want newest first", all)
	}

	limited, err := s.ListJobs(ctx, 2)
	if err != nil {
		t.Fatalf("ListJobs limit: %v", err)
	}
	if len(limited) != 2 || limited[0].ID != ids[2] || limited[1].ID != ids[1] {
		t.Errorf("ListJobs limit = %+v", limited)
	}
}

func TestCancelFlag(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	cancelled, err := s.CancelRequested(ctx, "job_x")
	if err != nil || cancelled {
		t.Fatalf("CancelRequested before request = %t, %v", cancelled, err)
	}
	if err := s.RequestCancel(ctx, "job_x"); err != nil {
		t.Fatalf("RequestCancel: %v", err)
	}
	cancelled, err = s.CancelRequested(ctx, "job_x")
	if err != nil || !cancelled {
		t.Fatalf("CancelRequested after request = %t, %v", cancelled, err)
	}
	if err := s.ClearCancel(ctx, "job_x"); err != nil {
		t.Fatalf("ClearCancel: %v", err)
	}
	cancelled, err = s.CancelRequested(ctx, "job_x")
	if err != nil || cancelled {
		t.Fatalf("CancelRequested after clear = %t, %v", cancelled, err)
	}
}

func TestPing(t *testing.T) {
	if err := newTestStore(t).Ping(context.Background()); err != nil {
		t.Errorf("Ping: %v", err)
	}
}

func TestStatusTerminal(t *testing.T) {
	tests := map[Status]bool{
		StatusQueued:    false,
		StatusRunning:   false,
		StatusSucceeded: true,
		StatusFailed:    true,
		StatusCancelled: true,
	}
	for status, want := range tests {
		if got := status.Terminal(); got != want {
			t.Errorf("%s.Terminal() = %t, want %t", status, got, want)
		}
	}
}
