package moderation

import (
	"context"
	"testing"
)

func TestIncrementRateInMemory(t *testing.T) {
	store := &SQLStore{
		rates: make(map[string]rateBucket),
	}
	ctx := context.Background()

	c1, err := store.IncrementRate(ctx, "g1@g.us", "msgspam", "u1", 10)
	if err != nil || c1 != 1 {
		t.Fatalf("expected count 1, got %d err=%v", c1, err)
	}
	c2, err := store.IncrementRate(ctx, "g1@g.us", "msgspam", "u1", 10)
	if err != nil || c2 != 2 {
		t.Fatalf("expected count 2, got %d err=%v", c2, err)
	}
}
