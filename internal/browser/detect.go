package browser

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// ErrBrowserNotFound is returned when no Chromium based browser can be located.
var ErrBrowserNotFound = errors.New("no Chromium based browser found; install Chromium or Google Chrome, or set browser.path")

// candidateExecutables lists executable names searched on PATH, in order.
var candidateExecutables = []string{
	"chromium", "chromium-browser", "chrome", "google-chrome", "google-chrome-stable",
	"google-chrome-beta", "google-chrome-unstable", "headless_shell", "headless-shell",
	"brave-browser", "brave", "microsoft-edge", "microsoft-edge-stable", "msedge", "thorium", "vivaldi",
}

// candidatePaths lists well known absolute install locations per platform.
func candidatePaths() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Google Chrome Canary.app/Contents/MacOS/Google Chrome Canary",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			filepath.Join(os.Getenv("HOME"), "Applications/Chromium.app/Contents/MacOS/Chromium"),
			filepath.Join(os.Getenv("HOME"), "Applications/Google Chrome.app/Contents/MacOS/Google Chrome"),
		}
	case "windows":
		pf := os.Getenv("ProgramFiles")
		pf86 := os.Getenv("ProgramFiles(x86)")
		local := os.Getenv("LocalAppData")
		return []string{
			filepath.Join(pf, "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(pf86, "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(local, "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(pf, "Chromium", "Application", "chrome.exe"),
			filepath.Join(local, "Chromium", "Application", "chrome.exe"),
			filepath.Join(pf, "Microsoft", "Edge", "Application", "msedge.exe"),
			filepath.Join(pf86, "Microsoft", "Edge", "Application", "msedge.exe"),
			filepath.Join(pf, "BraveSoftware", "Brave-Browser", "Application", "brave.exe"),
			filepath.Join(pf86, "BraveSoftware", "Brave-Browser", "Application", "brave.exe"),
		}
	default:
		return []string{
			"/usr/bin/chromium", "/usr/bin/chromium-browser", "/usr/bin/google-chrome", "/usr/bin/google-chrome-stable",
			"/usr/lib/chromium/chromium", "/usr/lib/chromium-browser/chromium-browser",
			"/snap/bin/chromium", "/opt/google/chrome/chrome", "/opt/google/chrome/google-chrome",
			"/usr/bin/brave-browser", "/usr/bin/microsoft-edge", "/usr/bin/microsoft-edge-stable",
			"/headless-shell/headless-shell", "/usr/local/bin/chromium", "/usr/local/bin/chrome",
		}
	}
}

// FindExecutable locates a Chromium based browser. The explicit path wins, then
// the SURFMONKEY_BROWSER_PATH / CHROME_PATH / CHROMIUM_PATH environment
// variables, then PATH lookups and finally well known install locations.
func FindExecutable(explicit string) (string, error) {
	if explicit != "" {
		if isExecutable(explicit) {
			return explicit, nil
		}
		if p, err := exec.LookPath(explicit); err == nil {
			return p, nil
		}
		return "", errors.New("browser executable not found at " + explicit)
	}
	for _, env := range []string{"SURFMONKEY_BROWSER_PATH", "CHROME_PATH", "CHROMIUM_PATH", "CHROME_BIN", "PUPPETEER_EXECUTABLE_PATH"} {
		if v := os.Getenv(env); v != "" && isExecutable(v) {
			return v, nil
		}
	}
	for _, name := range candidateExecutables {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	for _, p := range candidatePaths() {
		if isExecutable(p) {
			return p, nil
		}
	}
	return "", ErrBrowserNotFound
}

func isExecutable(p string) bool {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return st.Mode()&0o111 != 0
}
