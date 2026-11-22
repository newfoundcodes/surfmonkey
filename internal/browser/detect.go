package browser

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/newfoundcodes/surfmonkey/internal/bundled"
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

// systemBrowserPackage is the command that installs the browser on systems
// whose release builds cannot embed one. The package puts the executable at
// /usr/local/bin/chrome, which the lookup above finds.
func systemBrowserPackage(goos string) string {
	switch goos {
	case "freebsd":
		return "pkg install chromium"
	case "openbsd":
		return "pkg_add chromium"
	}
	return ""
}

// noBrowserHint is the advice for ErrBrowserNotFound on a platform.
func noBrowserHint(goos, goarch string) string {
	if bundled.Supported(goos, goarch) {
		return "this build has no embedded browser: use a release build (the browser is inside it), install Chromium or Google Chrome, or point browser.path / SURFMONKEY_BROWSER_PATH at an executable"
	}
	msg := "Chrome for Testing has no build for " + goos + "/" + goarch + ", so Surfmonkey runs the browser the system provides: install Chromium"
	if pkg := systemBrowserPackage(goos); pkg != "" {
		msg += " (`" + pkg + "` puts it at /usr/local/bin/chrome, where Surfmonkey looks)"
	}
	return msg + ", or point browser.path / SURFMONKEY_BROWSER_PATH at an executable"
}

// StartHint explains common browser start failures in actionable terms. It
// returns an empty string when the error is not recognised.
func StartHint(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	switch {
	case errors.Is(err, ErrBrowserNotFound):
		return noBrowserHint(runtime.GOOS, runtime.GOARCH)
	case strings.Contains(msg, "error while loading shared libraries") || strings.Contains(msg, "cannot open shared object file"):
		return "the browser needs Chromium's shared libraries. Debian/Ubuntu: apt install libnss3 libnspr4 libatk1.0-0 libatk-bridge2.0-0 libatspi2.0-0 libdbus-1-3 libexpat1 libgbm1 libglib2.0-0 libudev1 libx11-6 libxcb1 libxcomposite1 libxdamage1 libxext6 libxfixes3 libxkbcommon0 libxrandr2 libasound2 fonts-liberation; Fedora/RHEL: dnf install nss nspr atk at-spi2-atk at-spi2-core dbus-libs expat mesa-libgbm glib2 systemd-libs libX11 libxcb libXcomposite libXdamage libXext libXfixes libxkbcommon libXrandr alsa-lib liberation-fonts"
	case strings.Contains(msg, "Running as root without --no-sandbox"):
		return "Chromium refuses to sandbox as root: run Surfmonkey as an unprivileged user or set browser.noSandbox=true"
	case strings.Contains(msg, "Failed to move to new namespace") || strings.Contains(msg, "No usable sandbox") || strings.Contains(msg, "unprivileged_userns") || strings.Contains(msg, "clone(): Operation not permitted"):
		return "the Chromium sandbox needs unprivileged user namespaces (kernel.unprivileged_userns_clone=1, kernel.apparmor_restrict_unprivileged_userns=0 or an AppArmor profile granting userns); keep browser.sandboxFallback=true to run without the sandbox, or set browser.noSandbox=true"
	case strings.Contains(msg, "did not start within"):
		return "the browser did not answer in time: raise browser.startupTimeout, check free memory and /dev/shm (or keep --disable-dev-shm-usage), and run `surfmonkey doctor` with logging.level=debug to see Chromium's output"
	case strings.Contains(msg, "Operation not permitted") || strings.Contains(msg, "permission denied"):
		return "the browser executable or its directory is not accessible to this user; check browser.bundleDir permissions or run `surfmonkey browser install` as the service user"
	}
	return ""
}
