package browser

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// WarmUp launches the browser executable once, headless, renders a tiny
// document and exits. Chromium builds its font cache (fontconfig on Linux)
// and shader/GPU caches on the first run, which otherwise lands on the first
// request after installation — measured at several seconds on a fresh host.
// Packages call this from their post-install steps (`surfmonkey browser
// install --warm`); it is safe to call repeatedly.
func WarmUp(ctx context.Context, executable string, noSandbox bool) error {
	if executable == "" {
		return fmt.Errorf("warm up: no browser executable")
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	tmp, err := os.MkdirTemp("", "surfmonkey-warm-")
	if err != nil {
		return fmt.Errorf("warm up: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	args := []string{
		"--headless",
		"--disable-gpu",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-dev-shm-usage",
		"--disable-background-networking",
		"--disable-component-update",
		"--user-data-dir=" + tmp,
		"--virtual-time-budget=1000",
		"--dump-dom",
		// A few scripts so font fallback for Latin, CJK and emoji is exercised.
		"data:text/html;charset=utf-8,<p style='font-family:sans-serif'>warm up ABC abc 123</p><p>日本語 中文 한국어 Ελληνικά Кириллица العربية 😀</p>",
	}
	if noSandbox || (runtime.GOOS != "windows" && os.Geteuid() == 0) {
		args = append([]string{"--no-sandbox"}, args...)
	}
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Stdout = nil
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("warm up: browser did not exit within the time limit")
		}
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 400 {
			msg = msg[:400] + "…"
		}
		return fmt.Errorf("warm up: %w: %s", err, msg)
	}
	return nil
}
