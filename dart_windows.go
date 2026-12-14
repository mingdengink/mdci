package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func dartFormat(ctx context.Context, path string) *exec.Cmd {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".bat", ".cmd":
		// Flutter ships dart.bat. Keep the absolute SDK path out of the
		// command text, including when it contains spaces or shell characters.
		cmd := exec.CommandContext(ctx, "cmd.exe")
		cmd.Env = append(os.Environ(), "MDCI_DART="+path)
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /v:off /s /c ""%MDCI_DART%" format lib test"`}
		return cmd
	default:
		return exec.CommandContext(ctx, path, "format", "lib", "test")
	}
}
