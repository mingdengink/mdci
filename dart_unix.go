//go:build !windows

package main

import (
	"context"
	"os/exec"
)

func dartFormat(ctx context.Context, path string) *exec.Cmd {
	return exec.CommandContext(ctx, path, "format", "lib", "test")
}
