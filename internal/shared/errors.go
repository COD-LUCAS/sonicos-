package shared

import "errors"

var (
	// ErrNotConnected indicates the WhatsApp client is not connected.
	ErrNotConnected = errors.New("whatsapp client is not connected")
	// ErrNoMedia indicates a command expected media but none was found.
	ErrNoMedia = errors.New("no downloadable media found")
	// ErrUnsupportedMedia indicates the media kind is not supported.
	ErrUnsupportedMedia = errors.New("unsupported media type")
)
