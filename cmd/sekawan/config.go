package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
)

const appVersion = "0.1.0"

func homeDir() string {
	if v := os.Getenv("SEKAWAN_HOME"); v != "" {
		return v
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return ".sekawan"
	}
	return filepath.Join(h, ".sekawan")
}

func ensureHome() (string, error) {
	dir := homeDir()
	return dir, os.MkdirAll(dir, 0o700)
}

func listenAddr() string {
	if v := os.Getenv("SEKAWAN_ADDR"); v != "" {
		return v
	}
	return "127.0.0.1:7781"
}

func sessionDBPath() string  { return filepath.Join(homeDir(), "session.db") }
func messagesDBPath() string { return filepath.Join(homeDir(), "messages.db") }
func qrPNGPath() string      { return filepath.Join(homeDir(), "qr.png") }
func logPath() string        { return filepath.Join(homeDir(), "serve.log") }
func tokenPath() string      { return filepath.Join(homeDir(), "token") }
func mediaDir() string       { return filepath.Join(homeDir(), "media") }

// loadOrCreateToken returns the shared secret used between the CLI and the
// daemon. It protects the local API from other processes and web pages.
func loadOrCreateToken() (string, error) {
	if b, err := os.ReadFile(tokenPath()); err == nil {
		if t := strings.TrimSpace(string(b)); t != "" {
			return t, nil
		}
	}
	if _, err := ensureHome(); err != nil {
		return "", err
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	t := hex.EncodeToString(buf)
	return t, os.WriteFile(tokenPath(), []byte(t), 0o600)
}

func whatsmeowVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	for _, dep := range info.Deps {
		if dep.Path == "go.mau.fi/whatsmeow" {
			if dep.Replace != nil {
				return fmt.Sprintf("%s (replaced by %s %s)", dep.Version, dep.Replace.Path, dep.Replace.Version)
			}
			return dep.Version
		}
	}
	return "unknown"
}

func versionString() string {
	return fmt.Sprintf("sekawan %s, whatsmeow %s, %s %s/%s", appVersion, whatsmeowVersion(), runtime.Version(), runtime.GOOS, runtime.GOARCH)
}
