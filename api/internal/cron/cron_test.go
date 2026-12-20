package cron

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"prebell/api/internal/db"
)

// newTestDispatcher swaps job_run logging for a recorder, so no database is needed.
func newTestDispatcher(t *testing.T) (*Dispatcher, *[]string) {
	t.Helper()
	loc, _ := time.LoadLocation("Asia/Kolkata")
	d := NewDispatcher(nil, nil, loc)
	var mu sync.Mutex
	var logged []string
	d.run = func(ctx context.Context, _ *db.Queries, name string, fn func(context.Context) (int, any, error)) error {
		_, _, err := fn(ctx)
		mu.Lock()
		logged = append(logged, name)
		mu.Unlock()
		return err
	}
	return d, &logged
}

func TestTickRunsSyncJobsInline(t *testing.T) {
	d, logged := newTestDispatcher(t)
	d.Register(Job{Name: "a", Due: EveryTick(), Run: func(context.Context) (int, any, error) { return 1, nil, nil }})
	d.Register(Job{Name: "b", Due: func(context.Context, time.Time) (bool, error) { return false, nil },
		Run: func(context.Context) (int, any, error) { t.Fatal("b is not due"); return 0, nil, nil }})
	d.Register(Job{Name: "c", Due: EveryTick(), Run: func(context.Context) (int, any, error) { return 0, nil, errors.New("boom") }})
	res := d.Tick(context.Background(), time.Now())
	if len(res.Ran) != 2 || res.Ran[0] != "a" || res.Ran[1] != "c" || res.Errs["c"] != "boom" || len(res.Started) != 0 {
		t.Fatalf("tick %+v", res)
	}
	if len(*logged) != 2 {
		t.Fatalf("logged %v", *logged)
	}
}

func TestAsyncJobRunsInBackgroundAndNeverOverlaps(t *testing.T) {
	d, logged := newTestDispatcher(t)
	release := make(chan struct{})
	var runs, dueChecks atomic.Int32
	var sawCancel atomic.Bool
	d.Register(Job{
		Name: "slow", Async: true, Timeout: time.Minute,
		Due: func(context.Context, time.Time) (bool, error) { dueChecks.Add(1); return true, nil },
		Run: func(ctx context.Context) (int, any, error) {
			runs.Add(1)
			<-release
			sawCancel.Store(ctx.Err() != nil)
			return 0, nil, nil
		},
	})
	d.Register(Job{Name: "fast", Due: EveryTick(), Run: func(context.Context) (int, any, error) { return 0, nil, nil }})

	// The tick request is cancelled right after it answers (curl --max-time): the async run must survive.
	ctx, cancel := context.WithCancel(context.Background())
	res := d.Tick(ctx, time.Now())
	cancel()
	if len(res.Started) != 1 || res.Started[0] != "slow" || len(res.Ran) != 1 || res.Ran[0] != "fast" {
		t.Fatalf("first tick %+v", res)
	}
	// Second tick while the first run is still going: not started again, Due not even asked.
	res = d.Tick(context.Background(), time.Now())
	if len(res.Started) != 0 || dueChecks.Load() != 1 {
		t.Fatalf("second tick %+v, due checks %d", res, dueChecks.Load())
	}
	close(release)
	d.Wait()
	if runs.Load() != 1 || sawCancel.Load() {
		t.Fatalf("runs %d, cancelled %v", runs.Load(), sawCancel.Load())
	}
	// Finished: the next tick may start it again.
	release = make(chan struct{})
	close(release)
	res = d.Tick(context.Background(), time.Now())
	d.Wait()
	if len(res.Started) != 1 || runs.Load() != 2 {
		t.Fatalf("third tick %+v, runs %d", res, runs.Load())
	}
	n := 0
	for _, name := range *logged {
		if name == "slow" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("slow logged %d times: %v", n, *logged)
	}
}

func TestAsyncJobNotDueIsReleased(t *testing.T) {
	d, _ := newTestDispatcher(t)
	due := false
	d.Register(Job{Name: "x", Async: true,
		Due: func(context.Context, time.Time) (bool, error) { return due, nil },
		Run: func(context.Context) (int, any, error) { return 0, nil, nil }})
	if res := d.Tick(context.Background(), time.Now()); len(res.Started) != 0 {
		t.Fatalf("%+v", res)
	}
	due = true
	res := d.Tick(context.Background(), time.Now())
	d.Wait()
	if len(res.Started) != 1 {
		t.Fatalf("not started after becoming due: %+v", res)
	}
}
