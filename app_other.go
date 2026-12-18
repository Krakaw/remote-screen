//go:build !darwin

package main

import (
	"context"

	"remote-screen/internal/desktop"
)

func showStartupError(error) {}

func desktopHost(h *runningHost) desktop.Host { return h }

func runUI(ctx context.Context, h *runningHost, show bool) error {
	return runConsole(ctx, h, show)
}
