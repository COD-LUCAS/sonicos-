package app

import (
	"context"
	"net/http"

	"github.com/SafwanGanz/Sonicos/internal/functions/welcomecard"
)

// Run starts the HTTP server (if configured) and the WhatsApp bot, then blocks
// until the context is cancelled, performing a graceful shutdown.
func (a *App) Run(ctx context.Context) error {
	if a.server != nil {
		go func() {
			a.logger.Info("HTTP server starting", "addr", a.server.Addr, "port", a.cfg.Port)
			if err := a.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				a.logger.Error("HTTP server failed", "addr", a.server.Addr, "error", err)
			}
		}()
	} else {
		a.logger.Warn("HTTP server not configured; web console unavailable")
	}

	go welcomecard.WarmHelpCards()

	a.logger.Info("starting WhatsApp bot",
		"workers", a.cfg.Workers,
		"queue_size", a.cfg.QueueSize,
		"prefix", a.cfg.Prefix,
		"command_timeout", a.cfg.CommandTimeout.String(),
	)

	runErr := a.bot.Run(ctx)
	a.Shutdown(context.Background())
	return runErr
}
