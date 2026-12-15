package app

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestStopCancelsRootContextAndWaitsForWork(t *testing.T) {
	a := testApp(t)
	started := make(chan struct{})
	done := make(chan struct{})
	if !a.Services.Go(func() {
		close(started)
		<-a.Services.Context().Done()
		close(done)
	}) {
		t.Fatal("Go refused work before Stop")
	}
	<-started
	a.Stop()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("tracked work did not finish after Stop")
	}
	if err := a.Services.Context().Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("root context err = %v, want context.Canceled", err)
	}
	if a.Services.Go(func() {}) {
		t.Error("Go accepted work after Stop")
	}
}

func TestConcurrentStopWaitsForSameShutdown(t *testing.T) {
	a := testApp(t)
	started := make(chan struct{})
	release := make(chan struct{})
	if !a.Services.Go(func() {
		close(started)
		<-a.Services.Context().Done()
		<-release
	}) {
		t.Fatal("Go refused work before Stop")
	}
	<-started
	done := make(chan struct{}, 2)
	go func() { a.Stop(); done <- struct{}{} }()
	go func() { a.Stop(); done <- struct{}{} }()
	time.Sleep(20 * time.Millisecond)
	select {
	case <-done:
		t.Fatal("Stop returned before tracked work finished")
	default:
	}
	close(release)
	for i := 0; i < 2; i++ {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("concurrent Stop did not return")
		}
	}
	a.Stop() // idempotent
}
