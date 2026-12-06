package app

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/wdphoto/cardBot/update"
)

func TestMaybeCheckForUpdate_UpdateAvailable(t *testing.T) {
	t.Parallel()

	called := 0
	fake := updateChecker(func(_ context.Context, _ *http.Client, _, _, _ string) (update.CheckResult, error) {
		called++
		return update.CheckResult{Current: "0.4.1", Latest: "0.4.2", Update: true}, nil
	})

	latest, err := MaybeCheckForUpdate(context.Background(), nil, "0.4.1", fake)
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if latest != "0.4.2" {
		t.Fatalf("latest = %q, want 0.4.2", latest)
	}
	if called != 1 {
		t.Fatalf("checkLatest called %d times, want 1", called)
	}
}

func TestMaybeCheckForUpdate_UpToDate(t *testing.T) {
	t.Parallel()

	fake := updateChecker(func(_ context.Context, _ *http.Client, _, _, _ string) (update.CheckResult, error) {
		return update.CheckResult{Current: "0.4.1", Latest: "0.4.1", Update: false}, nil
	})

	latest, err := MaybeCheckForUpdate(context.Background(), nil, "0.4.1", fake)
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if latest != "" {
		t.Fatalf("latest = %q, want empty", latest)
	}
}

func TestUpdateCheckInheritsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	done := make(chan error, 1)
	fake := updateChecker(func(ctx context.Context, _ *http.Client, _, _, _ string) (update.CheckResult, error) {
		close(started)
		<-ctx.Done()
		return update.CheckResult{}, ctx.Err()
	})
	go func() { _, err := MaybeCheckForUpdate(ctx, nil, "test", fake); done <- err }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("check did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("check error=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("update check ignored command cancellation")
	}
}

func TestMaybeCheckForUpdate_Error(t *testing.T) {
	t.Parallel()

	fake := updateChecker(func(_ context.Context, _ *http.Client, _, _, _ string) (update.CheckResult, error) {
		return update.CheckResult{}, errors.New("boom")
	})

	latest, err := MaybeCheckForUpdate(context.Background(), nil, "0.4.1", fake)
	if err == nil {
		t.Fatal("expected error")
	}
	if latest != "" {
		t.Fatalf("latest = %q, want empty", latest)
	}
}
