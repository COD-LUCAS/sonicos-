package queue

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"github.com/polymorfa/hypermeow/proto/waE2E"
	"github.com/polymorfa/hypermeow/types"
	"github.com/polymorfa/hypermeow/types/events"
	"google.golang.org/protobuf/proto"
)

func openTestQueue(t *testing.T) *Queue {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite3: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	q, err := New(context.Background(), db, "sqlite3", nil)
	if err != nil {
		t.Fatalf("queue.New: %v", err)
	}
	return q
}

func makeQueueTestEvent(chat, id, text string) *events.Message {
	evt := &events.Message{
		Message: &waE2E.Message{Conversation: proto.String(text)},
	}
	evt.Info.Chat = types.NewJID(chat, types.GroupServer)
	evt.Info.Sender = types.NewJID("15551234567", types.DefaultUserServer)
	evt.Info.ID = types.MessageID(id)
	evt.Info.IsGroup = true
	evt.Info.Timestamp = time.Now().UTC()
	return evt
}

func TestQueueClaimReturningAndDuplicate(t *testing.T) {
	ctx := context.Background()
	q := openTestQueue(t)
	evt := makeQueueTestEvent("12345", "msg-1", "!help")

	inserted, err := q.Enqueue(ctx, evt)
	if err != nil || !inserted {
		t.Fatalf("Enqueue got inserted=%v err=%v, want true, nil", inserted, err)
	}

	attempts, claimed, err := q.Claim(ctx, evt.Info.Chat.String(), string(evt.Info.ID))
	if err != nil {
		t.Fatalf("Claim returned error: %v", err)
	}
	if !claimed || attempts != 1 {
		t.Fatalf("Claim got claimed=%v attempts=%d, want true, 1", claimed, attempts)
	}

	// Second Claim on an already-processing job must report claimed=false.
	attempts2, claimed2, err := q.Claim(ctx, evt.Info.Chat.String(), string(evt.Info.ID))
	if err != nil {
		t.Fatalf("second Claim returned error: %v", err)
	}
	if claimed2 || attempts2 != 0 {
		t.Fatalf("second Claim got claimed=%v attempts=%d, want false, 0", claimed2, attempts2)
	}
}

func TestQueueEnqueueAndClaimReleaseAndProcessPreClaimed(t *testing.T) {
	ctx := context.Background()
	q := openTestQueue(t)

	// Case 1: EnqueueAndClaim + ReleaseToPending -> Claim picks it up cleanly.
	evt1 := makeQueueTestEvent("12345", "msg-release", "!ping")
	inserted, err := q.EnqueueAndClaim(ctx, evt1)
	if err != nil || !inserted {
		t.Fatalf("EnqueueAndClaim got inserted=%v err=%v, want true, nil", inserted, err)
	}
	// Duplicate delivery must be collapsed.
	dup, err := q.EnqueueAndClaim(ctx, evt1)
	if err != nil || dup {
		t.Fatalf("duplicate EnqueueAndClaim got inserted=%v err=%v, want false, nil", dup, err)
	}

	if err := q.ReleaseToPending(ctx, evt1.Info.Chat.String(), string(evt1.Info.ID)); err != nil {
		t.Fatalf("ReleaseToPending failed: %v", err)
	}
	attempts, claimed, err := q.Claim(ctx, evt1.Info.Chat.String(), string(evt1.Info.ID))
	if err != nil || !claimed || attempts != 1 {
		t.Fatalf("Claim after ReleaseToPending got claimed=%v attempts=%d err=%v, want true, 1, nil", claimed, attempts, err)
	}

	// Case 2: ProcessPreClaimed invokes handler and marks the row completed.
	evt2 := makeQueueTestEvent("12345", "msg-preclaimed", "!help")
	inserted2, err := q.EnqueueAndClaim(ctx, evt2)
	if err != nil || !inserted2 {
		t.Fatalf("EnqueueAndClaim evt2 got inserted=%v err=%v", inserted2, err)
	}

	var calls int
	proc := NewProcessor(q, func(_ context.Context, got *events.Message) error {
		calls++
		if string(got.Info.ID) != "msg-preclaimed" {
			t.Fatalf("unexpected message id %q", got.Info.ID)
		}
		return nil
	}, nil)

	if err := proc.ProcessPreClaimed(ctx, evt2, 1); err != nil {
		t.Fatalf("ProcessPreClaimed failed: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected handler called once, got %d", calls)
	}
	if _, stillClaimable, err := q.Claim(ctx, evt2.Info.Chat.String(), string(evt2.Info.ID)); err != nil || stillClaimable {
		t.Fatalf("expected completed job not claimable, got claimable=%v err=%v", stillClaimable, err)
	}
}
