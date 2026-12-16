package shared

import "time"

// MessageState is the durable processing state of a queued message.
type MessageState string

const (
	StatePending    MessageState = "pending"
	StateProcessing MessageState = "processing"
	StateCompleted  MessageState = "completed"
	StateFailed     MessageState = "failed"
)

// RetryPolicy describes bounded retry behaviour.
type RetryPolicy struct {
	MaxAttempts int
	Base        time.Duration
	Max         time.Duration
}
