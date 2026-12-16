package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/SafwanGanz/Sonicos/internal/app"
)

func main() {
	chatMode := flag.Bool("chat", false, "Run local offline CLI chat simulator without connecting WhatsApp")
	chatGroup := flag.Bool("group", true, "Simulate group chat context when running with -chat")
	chatPrefix := flag.String("prefix", "", "Override command prefix in -chat mode")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *chatMode {
		if err := app.RunCLIChat(ctx, app.CLIChatOptions{
			GroupMode: *chatGroup,
			Prefix:    *chatPrefix,
		}); err != nil {
			slog.Error("cli chat failed", "error", err)
			os.Exit(1)
		}
		return
	}

	application, err := app.Bootstrap(ctx)
	if err != nil {
		slog.Error("startup failed", "error", err)
		os.Exit(1)
	}

	if err := application.Run(ctx); err != nil {
		slog.Error("bot stopped", "error", err)
		os.Exit(1)
	}
}
