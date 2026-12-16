// Package dispatcher centralizes outgoing WhatsApp sends with a controlled
// fallback/retry policy and explicit outcome tracking, so every reply goes
// through one path and unknown outcomes are never blindly retried.
package dispatcher

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/polymorfa/hypermeow"
	"github.com/polymorfa/hypermeow/proto/waE2E"
	"github.com/polymorfa/hypermeow/types"
)

// SendFunc is the low-level send operation (typically whatsmeow's SendMessage).
type SendFunc func(ctx context.Context, chat types.JID, msg *waE2E.Message) (*whatsmeow.SendResponse, error)

// StripFunc removes quoted context from a message for the fallback attempt.
type StripFunc func(msg *waE2E.Message) *waE2E.Message

// Sender coordinates outgoing sends with a single fallback attempt.
type Sender struct {
	send            SendFunc
	strip           StripFunc
	fallbackTimeout time.Duration
}

// New builds a Sender. send and strip must be non-nil.
func New(send SendFunc, strip StripFunc, fallbackTimeout time.Duration) *Sender {
	if fallbackTimeout <= 0 {
		fallbackTimeout = DefaultFallbackTimeout
	}
	return &Sender{send: send, strip: strip, fallbackTimeout: fallbackTimeout}
}

// Send sends msg to chat. On a definitive (pre-send) failure it retries once
// without quoted context. On an unknown outcome (e.g. timeout after the request
// was written) it does NOT retry, to avoid a duplicate send. It returns the
// response, the message actually sent, and the outcome state.
func (s *Sender) Send(ctx context.Context, chat types.JID, msg *waE2E.Message) (*whatsmeow.SendResponse, *waE2E.Message, State, error) {
	resp, err := s.send(ctx, chat, msg)
	if err == nil {
		return resp, msg, StateSent, nil
	}
	if isUnknownOutcome(err) {
		return nil, nil, StateUnknown, err
	}

	fallback := msg
	if s.strip != nil {
		fallback = s.strip(msg)
	}
	fallbackCtx, cancel := context.WithTimeout(context.Background(), s.fallbackTimeout)
	defer cancel()
	resp, err = s.send(fallbackCtx, chat, fallback)
	if err != nil {
		if isUnknownOutcome(err) {
			return nil, fallback, StateUnknown, err
		}
		return nil, fallback, StateFailed, err
	}
	return resp, fallback, StateSent, nil
}

// isUnknownOutcome reports whether err means the send result is indeterminate
// (the request may or may not have reached WhatsApp), so it must not be retried.
func isUnknownOutcome(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	return false
}
