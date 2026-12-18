//go:build !darwin

package main

import "context"

func showStartupError(error) {}

func runUI(ctx context.Context, _ *host, dashboard string, show bool) {
	runConsole(ctx, dashboard, show)
}
