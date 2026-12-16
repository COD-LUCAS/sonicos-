package shared

import (
	"context"
	"testing"
	"time"
)

func TestConcurrencyLimiters(t *testing.T) {
	rel1, err := AcquireRenderSlot(context.Background())
	if err != nil {
		t.Fatalf("acquire render slot 1: %v", err)
	}
	rel2, err := AcquireRenderSlot(context.Background())
	if err != nil {
		t.Fatalf("acquire render slot 2: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := AcquireRenderSlot(ctx); err == nil {
		t.Fatal("expected 3rd render slot acquisition to block and time out")
	}

	rel1()
	rel2()

	relM, err := AcquireMediaSlot(context.Background())
	if err != nil {
		t.Fatalf("acquire media slot: %v", err)
	}
	relM()
}
