package aigtd

import (
	"context"
	"testing"
	"time"

	"little-timer/internal/domain"
)

// spyQueue 只实现 jobQueue 两个方法,用于观测 worker 空转行为。
type spyQueue struct{ peeks, claims int }

func (s *spyQueue) PeekNextQueuedJob() (*domain.AIJobRow, error) { s.peeks++; return nil, nil }
func (s *spyQueue) ClaimNextQueuedJob() (*domain.AIJobRow, error) {
	s.claims++
	return nil, nil
}

// TestWorker_EmptyQueueNeverClaims 断言空队列时 worker 只做只读探测,一次写事务
// (ClaimNextQueuedJob 的 UPDATE...RETURNING)都不发起。
func TestWorker_EmptyQueueNeverClaims(t *testing.T) {
	spy := &spyQueue{}
	pool := newWorkerPool(spy, nil, nil, 1) // queue, aiTasks, settings, maxConc
	ctx, cancel := context.WithCancel(context.Background())
	pool.Start(ctx)
	time.Sleep(2 * time.Second)
	cancel()
	pool.Stop()
	pool.Wait()

	if spy.claims != 0 {
		t.Fatalf("claims = %d, want 0 (空队列不得发起写事务)", spy.claims)
	}
	if spy.peeks == 0 {
		t.Fatal("expected read-only probes")
	}
}
