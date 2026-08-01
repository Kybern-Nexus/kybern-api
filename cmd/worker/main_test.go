package main

import (
	"context"
	"errors"
	"testing"
)

func TestRunRuntimesCancelsSiblingsWhenOneStops(t *testing.T) {
	wantErr := errors.New("runtime failed")
	siblingStopped := make(chan struct{})
	err := runRuntimes(context.Background(), runtimeFunc(func(context.Context) error {
		return wantErr
	}), runtimeFunc(func(ctx context.Context) error {
		<-ctx.Done()
		close(siblingStopped)
		return nil
	}))
	if !errors.Is(err, wantErr) {
		t.Fatalf("runRuntimes() error = %v", err)
	}
	select {
	case <-siblingStopped:
	default:
		t.Fatal("sibling runtime was not stopped")
	}
}

type runtimeFunc func(context.Context) error

func (run runtimeFunc) Run(ctx context.Context) error { return run(ctx) }
