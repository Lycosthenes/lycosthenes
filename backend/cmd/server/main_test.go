package main

import (
	"context"
	"testing"
	"time"
)

func TestShutdownDrainsBeforeInterrupting(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan struct{})
	close(done)
	if !waitForShutdown(ctx, time.Second, func() { t.Fatal("canceled completed work") }, done, nil, done) {
		t.Fatal("did not drain")
	}
	running := make(chan struct{})
	if !waitForShutdown(ctx, time.Millisecond, func() { close(running) }, done, running) {
		t.Fatal("did not wait for cancellation")
	}
	timeout, stop := context.WithTimeout(ctx, 10*time.Millisecond)
	defer stop()
	if waitForShutdown(timeout, time.Millisecond, func() {}, make(chan struct{})) {
		t.Fatal("unresponsive worker reported completion")
	}
}
