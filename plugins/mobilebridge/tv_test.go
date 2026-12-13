package mobilebridge

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestIsTVWith(t *testing.T) {
	t.Run("available and tv=true", func(t *testing.T) {
		nat := newFakeNative(true)
		nat.tvReply = isTVReply{TV: true}

		tv, err := isTVWith(context.Background(), nat)
		if err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}
		if !tv {
			t.Fatal("expected tv=true, got false")
		}
		if calls := nat.recordedCalls(); len(calls) != 1 || calls[0] != "isTV" {
			t.Fatalf("expected [isTV], got %v", calls)
		}
	})

	t.Run("available and tv=false", func(t *testing.T) {
		nat := newFakeNative(true)
		nat.tvReply = isTVReply{TV: false}

		tv, err := isTVWith(context.Background(), nat)
		if err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}
		if tv {
			t.Fatal("expected tv=false, got true")
		}
		if calls := nat.recordedCalls(); len(calls) != 1 || calls[0] != "isTV" {
			t.Fatalf("expected [isTV], got %v", calls)
		}
	})

	t.Run("unavailable transport", func(t *testing.T) {
		nat := newFakeNative(false)

		tv, err := isTVWith(context.Background(), nat)
		if err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}
		if tv {
			t.Fatal("expected tv=false, got true")
		}
		if calls := nat.recordedCalls(); len(calls) != 0 {
			t.Fatalf("expected zero native calls when unavailable, got %v", calls)
		}
	})

	t.Run("nil transport", func(t *testing.T) {
		tv, err := isTVWith(context.Background(), nil)
		if err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}
		if tv {
			t.Fatal("expected tv=false, got true")
		}
	})

	t.Run("native error propagated", func(t *testing.T) {
		nat := newFakeNative(true)
		wantErr := errors.New("native failure")
		nat.tvErr = wantErr

		tv, err := isTVWith(context.Background(), nat)
		if !errors.Is(err, wantErr) {
			t.Fatalf("expected %v, got %v", wantErr, err)
		}
		if tv {
			t.Fatal("expected tv=false on error, got true")
		}
	})

	t.Run("ErrUnsupported returns false and nil", func(t *testing.T) {
		nat := newFakeNative(true)
		nat.tvErr = fmt.Errorf("isTV: %w", errors.ErrUnsupported)

		tv, err := isTVWith(context.Background(), nat)
		if err != nil {
			t.Fatalf("expected nil error for ErrUnsupported, got %v", err)
		}
		if tv {
			t.Fatal("expected tv=false for ErrUnsupported, got true")
		}
	})

	t.Run("top-level IsTV on desktop returns false and nil", func(t *testing.T) {
		tv, err := IsTV(context.Background())
		if err != nil {
			t.Fatalf("expected nil error on desktop, got %v", err)
		}
		if tv {
			t.Fatal("expected tv=false on desktop, got true")
		}
	})
}
