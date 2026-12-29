package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	sdk "github.com/thingspanel/device-connector-sdk-go"
)

func main() {
	info := sdk.FromEnv()
	if info.ServiceIdentifier == "" || info.InstanceID == "" {
		slog.Error("CONNECTOR_SERVICE_IDENTIFIER and CONNECTOR_INSTANCE_ID are required")
		os.Exit(1)
	}
	h := newHandler(info)
	server := sdk.NewServer(info, h)
	// Review-only managed switch; absence of the owner API never grants a write.
	if info.BackendURL != "" && info.RuntimeToken != "" && os.Getenv("BROADLINK_ENABLE_SWITCH_CONTROL") == "true" {
		owner, err := newBLControlOwner(server.Platform(), os.Getenv("BROADLINK_CONTROL_BINDINGS"))
		if err != nil {
			slog.Warn("Broadlink managed switch disabled: invalid operator bindings")
		} else {
			h.controlOwner = owner
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go h.runTelemetry(ctx)
	go startReconciliation(ctx, server.Platform(), h)
	if err := server.Run(ctx); err != nil {
		slog.Error("connector stopped", "error", err)
		os.Exit(1)
	}
}
