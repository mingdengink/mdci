package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDartWrapper(t *testing.T) {
	for _, ext := range []string{".bat", ".CMD"} {
		dir := filepath.Join(t.TempDir(), "SDK ! & (test)")
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "dart"+ext)
		if err := os.WriteFile(file, []byte("@echo %*\r\n@exit /b 0\r\n"), 0644); err != nil {
			t.Fatal(err)
		}
		cmd := dartFormat(context.Background(), file)
		out, err := cmd.CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != "format lib test" {
			t.Fatalf("%s: %q %v", ext, out, err)
		}
	}
}
