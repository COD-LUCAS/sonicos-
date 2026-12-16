package dispatcher

import "github.com/polymorfa/hypermeow"

// State is the delivery outcome of a dispatched send.
type State string

const (
	StateQueued  State = "queued"
	StateSending State = "sending"
	StateSent    State = "sent"
	StateFailed  State = "failed"
	StateUnknown State = "unknown"
)

// Result is the outcome of a dispatched send.
type Result struct {
	Response *whatsmeow.SendResponse
	Attempts int
	State    State
}

// OK reports whether the send was confirmed sent.
func (r Result) OK() bool { return r.State == StateSent && r.Response != nil }
