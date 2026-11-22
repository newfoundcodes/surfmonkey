// Package charts tests the Helm chart in charts/surfmonkey by rendering it with
// the helm binary and checking the manifests. The tests skip when helm is not
// installed; set HELM_BIN to choose a binary (CI runs them with Helm 3 and 4).
//
// The rendered configuration is loaded by the server's own configuration
// loader, with the environment the pod would get, so a setting the chart writes
// that the server rejects fails here and not in a crash loop.
package charts

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

const (
	chartDir = "surfmonkey"
	release  = "rel"
	ns       = "tests"
)

type obj = map[string]any

func helmBin(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("HELM_BIN"); p != "" {
		return p
	}
	p, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is not installed; set HELM_BIN to run the chart tests")
	}
	return p
}

// helm runs the binary in this directory.
func helm(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	cmd := exec.Command(helmBin(t), args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

// render runs `helm template` and returns the manifests.
func render(t *testing.T, args ...string) []obj {
	t.Helper()
	full := append([]string{"template", release, chartDir, "--namespace", ns}, args...)
	out, stderr, err := helm(t, full...)
	if err != nil {
		t.Fatalf("helm %s: %v\n%s", strings.Join(full, " "), err, stderr)
	}
	return parse(t, out)
}

// renderFails runs `helm template` expecting an error and returns its message.
func renderFails(t *testing.T, args ...string) string {
	t.Helper()
	full := append([]string{"template", release, chartDir, "--namespace", ns}, args...)
	out, stderr, err := helm(t, full...)
	if err == nil {
		t.Fatalf("helm %s succeeded, want an error:\n%s", strings.Join(full, " "), out)
	}
	return stderr
}

func parse(t *testing.T, manifests string) []obj {
	t.Helper()
	var docs []obj
	dec := yaml.NewDecoder(strings.NewReader(manifests))
	for {
		var d obj
		err := dec.Decode(&d)
		if errors.Is(err, io.EOF) {
			return docs
		}
		if err != nil {
			t.Fatalf("parse the manifests: %v\n%s", err, manifests)
		}
		if d != nil {
			docs = append(docs, d)
		}
	}
}

// at follows a path of map keys and list indexes.
func at(v any, path ...string) any {
	for _, p := range path {
		switch x := v.(type) {
		case obj:
			v = x[p]
		case []any:
			i, err := strconv.Atoi(p)
			if err != nil || i < 0 || i >= len(x) {
				return nil
			}
			v = x[i]
		default:
			return nil
		}
	}
	return v
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func kinds(docs []obj) []string {
	out := make([]string, 0, len(docs))
	for _, d := range docs {
		out = append(out, str(d["kind"]))
	}
	sort.Strings(out)
	return out
}

func ofKind(docs []obj, kind string) []obj {
	var out []obj
	for _, d := range docs {
		if d["kind"] == kind {
			out = append(out, d)
		}
	}
	return out
}

// one returns the only manifest of a kind, or nil when there is none.
func one(t *testing.T, docs []obj, kind string) obj {
	t.Helper()
	found := ofKind(docs, kind)
	switch len(found) {
	case 0:
		return nil
	case 1:
		return found[0]
	}
	t.Fatalf("%d manifests of kind %s", len(found), kind)
	return nil
}

// deployment returns the Deployment, which every render has.
func deployment(t *testing.T, docs []obj) obj {
	t.Helper()
	d := one(t, docs, "Deployment")
	if d == nil {
		t.Fatalf("no Deployment among %v", kinds(docs))
	}
	return d
}

func container(t *testing.T, docs []obj) obj {
	t.Helper()
	c, _ := at(deployment(t, docs), "spec", "template", "spec", "containers", "0").(obj)
	if c == nil {
		t.Fatal("the Deployment has no container")
	}
	return c
}

// envOf returns the container's literal environment as a map.
func envOf(c obj) map[string]string {
	env := map[string]string{}
	list, _ := c["env"].([]any)
	for _, e := range list {
		m, _ := e.(obj)
		env[str(m["name"])] = str(m["value"])
	}
	return env
}

func valueSets(t *testing.T) []string {
	t.Helper()
	var files []string
	for _, pattern := range []string{filepath.Join(chartDir, "ci", "*.yaml"), filepath.Join("testdata", "*.yaml")} {
		m, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	if len(files) < 8 {
		t.Fatalf("only %d value sets found: %v", len(files), files)
	}
	return files
}

// serverConfig loads the rendered configuration the way the server does in the
// pod: the ConfigMap's config.yaml plus the environment of the container, with
// the secret files the chart mounts written to a temporary directory.
func serverConfig(t *testing.T, docs []obj) *config.Config {
	t.Helper()
	cm := one(t, docs, "ConfigMap")
	if cm == nil {
		t.Fatal("no ConfigMap")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(file, []byte(str(at(cm, "data", "config.yaml"))), 0o600); err != nil {
		t.Fatal(err)
	}
	secretDir := filepath.Join(dir, "secrets")
	if err := os.MkdirAll(secretDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// The chart's own Secret, or placeholders for one the user manages.
	entries := map[string]string{}
	if sec := one(t, docs, "Secret"); sec != nil {
		data, _ := sec["data"].(obj)
		for k, v := range data {
			raw, err := base64.StdEncoding.DecodeString(str(v))
			if err != nil {
				t.Fatalf("secret entry %s: %v", k, err)
			}
			entries[k] = string(raw)
		}
	}
	const mount = "/run/secrets/surfmonkey/"
	for name, value := range envOf(container(t, docs)) {
		if strings.HasPrefix(value, mount) {
			entry := strings.TrimPrefix(value, mount)
			content, ok := entries[entry]
			if !ok {
				content = "user-managed-" + entry + "-0123456789abcdef"
			}
			p := filepath.Join(secretDir, entry)
			if err := os.WriteFile(p, []byte(content+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			value = p
		}
		t.Setenv(name, value)
	}
	cfg, _, err := config.LoadWith(file, false, "")
	if err != nil {
		t.Fatalf("the server cannot load the rendered configuration: %v\n%s", err, at(cm, "data", "config.yaml"))
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("the server rejects the rendered configuration: %v\n%s", err, at(cm, "data", "config.yaml"))
	}
	return cfg
}

func TestDefaultRender(t *testing.T) {
	docs := render(t)
	want := []string{"ConfigMap", "Deployment", "Pod", "PodDisruptionBudget", "Secret", "Service", "ServiceAccount"}
	if got := kinds(docs); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
	dep := deployment(t, docs)
	if got := at(dep, "spec", "replicas"); got != 2 {
		t.Errorf("replicas = %v, want 2", got)
	}
	c := container(t, docs)
	if got := str(c["image"]); got != "ghcr.io/newfoundcodes/surfmonkey:1.0.0" {
		t.Errorf("image = %q", got)
	}
	if got := at(dep, "spec", "template", "spec", "terminationGracePeriodSeconds"); got != 60 {
		t.Errorf("terminationGracePeriodSeconds = %v", got)
	}
	probes := map[string]string{"startupProbe": "/readyz", "readinessProbe": "/readyz", "livenessProbe": "/livez"}
	for name, path := range probes {
		if got := str(at(c, name, "httpGet", "path")); got != path {
			t.Errorf("%s path = %q, want %q", name, got, path)
		}
	}
}

// TestRestrictedPodSecurity checks the pods against the Pod Security Standards
// "restricted" profile, the way an admission controller would.
func TestRestrictedPodSecurity(t *testing.T) {
	for _, set := range append([]string{""}, valueSets(t)...) {
		name := set
		if name == "" {
			name = "defaults"
		}
		t.Run(name, func(t *testing.T) {
			var args []string
			if set != "" {
				args = []string{"-f", set}
			}
			docs := render(t, args...)
			pods := map[string]obj{
				"Deployment": at(deployment(t, docs), "spec", "template").(obj),
			}
			if p := one(t, docs, "Pod"); p != nil {
				pods["test Pod"] = obj{"spec": p["spec"]}
			}
			for label, pod := range pods {
				checkRestricted(t, label, at(pod, "spec").(obj))
			}
		})
	}
}

func checkRestricted(t *testing.T, label string, spec obj) {
	t.Helper()
	for _, field := range []string{"hostNetwork", "hostPID", "hostIPC"} {
		if spec[field] == true {
			t.Errorf("%s: %s is true", label, field)
		}
	}
	allowedVolumes := map[string]bool{"configMap": true, "secret": true, "emptyDir": true, "persistentVolumeClaim": true, "projected": true, "downwardAPI": true, "csi": true, "ephemeral": true, "name": true}
	vols, _ := spec["volumes"].([]any)
	for _, v := range vols {
		for k := range v.(obj) {
			if !allowedVolumes[k] {
				t.Errorf("%s: volume type %q is not allowed by the restricted profile", label, k)
			}
		}
	}
	podSC, _ := spec["securityContext"].(obj)
	seccomp := func(sc obj) string { return str(at(sc, "seccompProfile", "type")) }
	for _, c := range spec["containers"].([]any) {
		c := c.(obj)
		sc, _ := c["securityContext"].(obj)
		cn := label + "/" + str(c["name"])
		if sc["privileged"] == true {
			t.Errorf("%s: privileged", cn)
		}
		if sc["allowPrivilegeEscalation"] != false {
			t.Errorf("%s: allowPrivilegeEscalation must be false, got %v", cn, sc["allowPrivilegeEscalation"])
		}
		drop, _ := at(sc, "capabilities", "drop").([]any)
		if len(drop) != 1 || drop[0] != "ALL" {
			t.Errorf("%s: capabilities.drop = %v, want [ALL]", cn, drop)
		}
		if add, _ := at(sc, "capabilities", "add").([]any); len(add) > 0 {
			t.Errorf("%s: capabilities.add = %v", cn, add)
		}
		if sc["runAsNonRoot"] != true && podSC["runAsNonRoot"] != true {
			t.Errorf("%s: runAsNonRoot is not true", cn)
		}
		if u, ok := podSC["runAsUser"].(int); ok && u == 0 {
			t.Errorf("%s: runs as root", cn)
		}
		if got := firstNonEmpty(seccomp(sc), seccomp(podSC)); got != "RuntimeDefault" && got != "Localhost" {
			t.Errorf("%s: seccomp profile = %q, the restricted profile requires RuntimeDefault or Localhost", cn, got)
		}
		for _, p := range ports(c) {
			if p["hostPort"] != nil {
				t.Errorf("%s: hostPort", cn)
			}
		}
	}
}

func ports(c obj) []obj {
	list, _ := c["ports"].([]any)
	out := make([]obj, 0, len(list))
	for _, p := range list {
		out = append(out, p.(obj))
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func TestServerAcceptsTheRenderedConfiguration(t *testing.T) {
	for _, set := range valueSets(t) {
		t.Run(filepath.Base(set), func(t *testing.T) {
			docs := render(t, "-f", set)
			cfg := serverConfig(t, docs)
			if cfg.Browser.BundleDir != "/opt/surfmonkey/browser" {
				t.Errorf("browser.bundleDir = %q: the chart's config replaces the image's, so it must name where the image unpacked the browser", cfg.Browser.BundleDir)
			}
			if cfg.Security.MaxConcurrentRequests < 1 {
				t.Errorf("maxConcurrentRequests = %d", cfg.Security.MaxConcurrentRequests)
			}
			if cfg.Server.Host != "0.0.0.0" {
				t.Errorf("server.host = %q: the pod must listen on all interfaces", cfg.Server.Host)
			}
		})
	}
}

func TestSlotsPublicURLAndPort(t *testing.T) {
	docs := render(t, "--set", "slots=12", "--set", "publicUrl=https://render.example.com", "--set", "config.server.port=8080")
	cfg := serverConfig(t, docs)
	if cfg.Security.MaxConcurrentRequests != 12 {
		t.Errorf("maxConcurrentRequests = %d, want 12", cfg.Security.MaxConcurrentRequests)
	}
	if cfg.Server.PublicURL != "https://render.example.com" {
		t.Errorf("publicUrl = %q", cfg.Server.PublicURL)
	}
	c := container(t, docs)
	if got := at(c, "ports", "0", "containerPort"); got != 8080 {
		t.Errorf("containerPort = %v, want 8080", got)
	}
	if got := at(c, "readinessProbe", "httpGet", "port"); got != "http" {
		t.Errorf("probes must use the named port, got %v", got)
	}
	// The scrape annotations follow the port.
	ann := at(deployment(t, docs), "spec", "template", "metadata", "annotations").(obj)
	if got := str(ann["prometheus.io/port"]); got != "8080" {
		t.Errorf("prometheus.io/port = %q", got)
	}
}

func TestImage(t *testing.T) {
	digest := "sha256:" + strings.Repeat("ab", 32)
	tests := []struct {
		name  string
		args  []string
		image string
		user  int
	}{
		{"defaults", nil, "ghcr.io/newfoundcodes/surfmonkey:1.0.0", 10001},
		{"distroless", []string{"--set", "image.variant=distroless"}, "ghcr.io/newfoundcodes/surfmonkey:1.0.0-distroless", 65532},
		{"tag", []string{"--set", "image.tag=2.1.0"}, "ghcr.io/newfoundcodes/surfmonkey:2.1.0", 10001},
		{"browser version tag", []string{"--set-string", "image.tag=158.0"}, "ghcr.io/newfoundcodes/surfmonkey:158.0", 10001},
		{"tag and distroless", []string{"--set", "image.tag=2.1.0,image.variant=distroless"}, "ghcr.io/newfoundcodes/surfmonkey:2.1.0-distroless", 65532},
		{"digest", []string{"--set", "image.digest=" + digest}, "ghcr.io/newfoundcodes/surfmonkey@" + digest, 10001},
		{"mirror", []string{"--set", "image.repository=registry.internal/mirror/surfmonkey"}, "registry.internal/mirror/surfmonkey:1.0.0", 10001},
		{"user override", []string{"--set", "podSecurity.runAsUser=20000"}, "ghcr.io/newfoundcodes/surfmonkey:1.0.0", 20000},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			docs := render(t, tc.args...)
			if got := str(container(t, docs)["image"]); got != tc.image {
				t.Errorf("image = %q, want %q", got, tc.image)
			}
			psc := at(deployment(t, docs), "spec", "template", "spec", "securityContext").(obj)
			for _, field := range []string{"runAsUser", "runAsGroup", "fsGroup"} {
				if psc[field] != tc.user {
					t.Errorf("%s = %v, want %d", field, psc[field], tc.user)
				}
			}
			// The test pod runs the same image as the Deployment.
			if got := str(at(one(t, docs, "Pod"), "spec", "containers", "0", "image")); got != tc.image {
				t.Errorf("test pod image = %q, want %q", got, tc.image)
			}
		})
	}
}

func TestSandboxModes(t *testing.T) {
	tests := []struct {
		name                string
		args                []string
		noSandbox, fallback bool
		seccomp             string
	}{
		{"fallback by default", nil, false, true, "RuntimeDefault"},
		{"disabled", []string{"--set", "sandbox.mode=disabled"}, true, false, "RuntimeDefault"},
		{"required with a local profile", []string{"--set", "sandbox.mode=required", "--set", "podSecurity.seccomp.type=Localhost"}, false, false, "Localhost"},
		{"fallback with an unconfined profile", []string{"--set", "podSecurity.seccomp.type=Unconfined"}, false, true, "Unconfined"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			docs := render(t, tc.args...)
			cfg := serverConfig(t, docs)
			if cfg.Browser.NoSandbox != tc.noSandbox || cfg.Browser.SandboxFallback != tc.fallback {
				t.Errorf("noSandbox=%v sandboxFallback=%v, want %v and %v", cfg.Browser.NoSandbox, cfg.Browser.SandboxFallback, tc.noSandbox, tc.fallback)
			}
			psc := at(deployment(t, docs), "spec", "template", "spec", "securityContext").(obj)
			if got := str(at(psc, "seccompProfile", "type")); got != tc.seccomp {
				t.Errorf("seccomp type = %q, want %q", got, tc.seccomp)
			}
			if tc.seccomp == "Localhost" {
				if got := str(at(psc, "seccompProfile", "localhostProfile")); got != "surfmonkey/seccomp.json" {
					t.Errorf("localhostProfile = %q", got)
				}
			} else if at(psc, "seccompProfile", "localhostProfile") != nil {
				t.Errorf("localhostProfile set for %s", tc.seccomp)
			}
		})
	}
	msg := renderFails(t, "--set", "sandbox.mode=required")
	if !strings.Contains(msg, "user namespaces") || !strings.Contains(msg, "Localhost") {
		t.Errorf("sandbox.mode=required with RuntimeDefault: unhelpful error:\n%s", msg)
	}
}

func TestKeys(t *testing.T) {
	t.Run("generated by default", func(t *testing.T) {
		docs := render(t)
		sec := one(t, docs, "Secret")
		if sec == nil {
			t.Fatal("no Secret")
		}
		if got := str(at(sec, "metadata", "name")); got != release+"-surfmonkey-keys" {
			t.Errorf("secret name = %q", got)
		}
		data := sec["data"].(obj)
		for _, entry := range []string{"api-keys", "admin-keys", "token-secret"} {
			raw, err := base64.StdEncoding.DecodeString(str(data[entry]))
			if err != nil || len(raw) < 32 {
				t.Errorf("%s: %q (%v), want 32 or more generated characters", entry, raw, err)
			}
		}
		env := envOf(container(t, docs))
		for name, entry := range map[string]string{
			"SURFMONKEY_SECURITY_API_KEYS_FILE":      "api-keys",
			"SURFMONKEY_SECURITY_ADMIN_KEYS_FILE":    "admin-keys",
			"SURFMONKEY_SECURITY_TOKENS_SECRET_FILE": "token-secret",
		} {
			if env[name] != "/run/secrets/surfmonkey/"+entry {
				t.Errorf("%s = %q", name, env[name])
			}
		}
		cfg := serverConfig(t, docs)
		if len(cfg.Security.APIKeys) != 1 || len(cfg.Security.AdminKeys) != 1 || len(cfg.Security.Tokens.Secret) < 16 {
			t.Errorf("the server did not read the keys: api=%d admin=%d token=%d chars", len(cfg.Security.APIKeys), len(cfg.Security.AdminKeys), len(cfg.Security.Tokens.Secret))
		}
		// Generated keys must not roll the pods: nothing explicit changed.
		ann := at(deployment(t, docs), "spec", "template", "metadata", "annotations").(obj)
		if _, ok := ann["checksum/keys"]; ok {
			t.Error("checksum/keys is set for generated keys")
		}
	})
	t.Run("explicit values", func(t *testing.T) {
		args := make([]string, 0, 4)
		args = append(args, "-f", filepath.Join(chartDir, "ci", "explicit-keys-values.yaml"))
		docs := render(t, args...)
		data := one(t, docs, "Secret")["data"].(obj)
		decode := func(entry string) string {
			raw, err := base64.StdEncoding.DecodeString(str(data[entry]))
			if err != nil {
				t.Fatal(err)
			}
			return string(raw)
		}
		if decode("api-keys") != "ci-api-key-0123456789abcdef" || decode("admin-keys") != "ci-admin-key-0123456789abcdef" {
			t.Errorf("keys = %q, %q", decode("api-keys"), decode("admin-keys"))
		}
		cfg := serverConfig(t, docs)
		if len(cfg.Security.APIKeys) != 1 || cfg.Security.APIKeys[0] != "ci-api-key-0123456789abcdef" {
			t.Errorf("api keys = %v", cfg.Security.APIKeys)
		}
		if cfg.Security.Tokens.Secret != "ci-token-secret-0123456789abcdef0123" {
			t.Errorf("token secret = %q", cfg.Security.Tokens.Secret)
		}
		sum := func() string {
			ann := at(deployment(t, render(t, args...)), "spec", "template", "metadata", "annotations").(obj)
			return str(ann["checksum/keys"])
		}
		first := sum()
		if first == "" || first != sum() {
			t.Errorf("checksum/keys must be set and stable across renders: %q vs %q", first, sum())
		}
		changed := render(t, append(args, "--set", "keys.apiKeys[0]=another-key-0123456789abcdef")...)
		if got := str(at(deployment(t, changed), "spec", "template", "metadata", "annotations", "checksum/keys")); got == first {
			t.Error("changing a key does not change checksum/keys, so the pods would not roll")
		}
	})
	t.Run("several keys", func(t *testing.T) {
		docs := render(t, "--set", "keys.apiKeys[0]=first-key-0123456789abcdef", "--set", "keys.apiKeys[1]=second-key-0123456789abcdef")
		cfg := serverConfig(t, docs)
		if len(cfg.Security.APIKeys) != 2 {
			t.Errorf("api keys = %v, want two", cfg.Security.APIKeys)
		}
	})
	t.Run("existing secret", func(t *testing.T) {
		docs := render(t, "--set", "keys.existingSecret=mine", "--set", "keys.secretKeys.apiKeys=k", "--set", "keys.secretKeys.tokenSecret=")
		if one(t, docs, "Secret") != nil {
			t.Error("the chart creates a Secret next to the user's")
		}
		env := envOf(container(t, docs))
		if env["SURFMONKEY_SECURITY_API_KEYS_FILE"] != "/run/secrets/surfmonkey/k" {
			t.Errorf("api keys file = %q", env["SURFMONKEY_SECURITY_API_KEYS_FILE"])
		}
		if env["SURFMONKEY_SECURITY_ADMIN_KEYS_FILE"] != "/run/secrets/surfmonkey/admin-keys" {
			t.Errorf("admin keys file = %q", env["SURFMONKEY_SECURITY_ADMIN_KEYS_FILE"])
		}
		if _, ok := env["SURFMONKEY_SECURITY_TOKENS_SECRET_FILE"]; ok {
			t.Error("an empty secretKeys.tokenSecret still sets the token secret file")
		}
		vols := at(deployment(t, docs), "spec", "template", "spec", "volumes").([]any)
		var secretName string
		for _, v := range vols {
			if str(at(v, "name")) == "keys" {
				secretName = str(at(v, "secret", "secretName"))
			}
		}
		if secretName != "mine" {
			t.Errorf("the keys volume uses secret %q, want mine", secretName)
		}
		serverConfig(t, docs)
	})
	t.Run("nothing configured", func(t *testing.T) {
		docs := render(t, "-f", filepath.Join("testdata", "everything-off.yaml"))
		if one(t, docs, "Secret") != nil {
			t.Error("a Secret is rendered with generate=false and no values")
		}
		env := envOf(container(t, docs))
		for name := range env {
			if strings.HasSuffix(name, "_FILE") {
				t.Errorf("%s is set without any key", name)
			}
		}
		pod := at(deployment(t, docs), "spec", "template", "spec").(obj)
		for _, v := range pod["volumes"].([]any) {
			if str(at(v, "name")) == "keys" {
				t.Error("the keys volume is mounted without any key")
			}
		}
		serverConfig(t, docs)
	})
}

func TestAutoscaling(t *testing.T) {
	t.Run("cpu", func(t *testing.T) {
		docs := render(t, "--set", "autoscaling.enabled=true")
		hpa := one(t, docs, "HorizontalPodAutoscaler")
		if hpa == nil {
			t.Fatal("no HorizontalPodAutoscaler")
		}
		if at(deployment(t, docs), "spec", "replicas") != nil {
			t.Error("the Deployment sets replicas next to an HPA, so every upgrade resets the scale")
		}
		if got := at(hpa, "spec", "minReplicas"); got != 2 {
			t.Errorf("minReplicas = %v", got)
		}
		metrics := at(hpa, "spec", "metrics").([]any)
		if len(metrics) != 1 || str(at(metrics[0], "resource", "name")) != "cpu" || at(metrics[0], "resource", "target", "averageUtilization") != 65 {
			t.Errorf("metrics = %v", metrics)
		}
		if got := at(hpa, "spec", "behavior", "scaleDown", "stabilizationWindowSeconds"); got != 300 {
			t.Errorf("scale down is not damped: %v", got)
		}
		if got := str(at(hpa, "spec", "scaleTargetRef", "name")); got != str(at(deployment(t, docs), "metadata", "name")) {
			t.Errorf("scaleTargetRef = %q", got)
		}
	})
	t.Run("slots", func(t *testing.T) {
		docs := render(t, "-f", filepath.Join("testdata", "slots-autoscaling.yaml"))
		hpa := one(t, docs, "HorizontalPodAutoscaler")
		metrics := at(hpa, "spec", "metrics").([]any)
		if len(metrics) != 2 {
			t.Fatalf("metrics = %v, want cpu and slots", metrics)
		}
		slots := metrics[1]
		if str(at(slots, "type")) != "Pods" || str(at(slots, "pods", "metric", "name")) != "surfmonkey_browser_slots_in_use" || str(at(slots, "pods", "target", "averageValue")) != "6" {
			t.Errorf("slots metric = %v", slots)
		}
		if got := at(hpa, "spec", "maxReplicas"); got != 12 {
			t.Errorf("maxReplicas = %v", got)
		}
	})
	t.Run("custom metrics only", func(t *testing.T) {
		docs := render(t, "--set", "autoscaling.enabled=true", "--set", "autoscaling.cpu.enabled=false",
			"--set", "autoscaling.metrics[0].type=Pods", "--set", "autoscaling.metrics[0].pods.metric.name=queue_depth",
			"--set", "autoscaling.metrics[0].pods.target.type=AverageValue", "--set", "autoscaling.metrics[0].pods.target.averageValue=3")
		metrics := at(one(t, docs, "HorizontalPodAutoscaler"), "spec", "metrics").([]any)
		if len(metrics) != 1 || str(at(metrics[0], "pods", "metric", "name")) != "queue_depth" {
			t.Errorf("metrics = %v", metrics)
		}
	})
	fails := map[string][]string{
		"no metric":          {"autoscaling.enabled=true", "autoscaling.cpu.enabled=false"},
		"max below min":      {"autoscaling.enabled=true", "autoscaling.minReplicas=5", "autoscaling.maxReplicas=3"},
		"target above slots": {"autoscaling.enabled=true", "autoscaling.slots.enabled=true", "autoscaling.slots.targetAverage=9", "slots=6"},
	}
	for name, sets := range fails {
		t.Run(name, func(t *testing.T) {
			args := make([]string, 0, 2*len(sets))
			for _, s := range sets {
				args = append(args, "--set", s)
			}
			msg := renderFails(t, args...)
			if !strings.Contains(msg, "autoscaling.") {
				t.Errorf("the error does not name the setting:\n%s", msg)
			}
		})
	}
}

func TestPersistence(t *testing.T) {
	docs := render(t, "-f", filepath.Join(chartDir, "ci", "persistence-values.yaml"))
	pvc := one(t, docs, "PersistentVolumeClaim")
	if pvc == nil {
		t.Fatal("no PersistentVolumeClaim")
	}
	vols := at(deployment(t, docs), "spec", "template", "spec", "volumes").([]any)
	var claim string
	for _, v := range vols {
		if str(at(v, "name")) == "state" {
			claim = str(at(v, "persistentVolumeClaim", "claimName"))
			if at(v, "emptyDir") != nil {
				t.Error("the state volume is both an emptyDir and a claim")
			}
		}
	}
	if claim != str(at(pvc, "metadata", "name")) {
		t.Errorf("claimName = %q, claim = %q", claim, at(pvc, "metadata", "name"))
	}

	existing := render(t, "--set", "persistence.enabled=true", "--set", "persistence.existingClaim=data", "--set", "replicaCount=1")
	if one(t, existing, "PersistentVolumeClaim") != nil {
		t.Error("a claim is created next to existingClaim")
	}
	shared := render(t, "--set", "persistence.enabled=true", "--set", "persistence.accessModes[0]=ReadWriteMany")
	if one(t, shared, "PersistentVolumeClaim") == nil {
		t.Error("a ReadWriteMany claim is refused with several replicas")
	}
	msg := renderFails(t, "--set", "persistence.enabled=true")
	if !strings.Contains(msg, "ReadWriteOnce") || !strings.Contains(msg, "replicaCount") {
		t.Errorf("two replicas on a ReadWriteOnce claim: unhelpful error:\n%s", msg)
	}
	renderFails(t, "--set", "persistence.enabled=true", "--set", "replicaCount=1", "--set", "autoscaling.enabled=true")
}

func TestNetworkPolicy(t *testing.T) {
	docs := render(t, "-f", filepath.Join("testdata", "hardened.yaml"))
	np := one(t, docs, "NetworkPolicy")
	if np == nil {
		t.Fatal("no NetworkPolicy")
	}
	text, _ := yaml.Marshal(np)
	s := string(text)
	for _, want := range []string{"169.254.0.0/16", "10.0.0.0/8", "k8s-app: kube-dns", "fc00::/7", "169.254.20.10/32", "surfmonkey-test"} {
		if !strings.Contains(s, want) {
			t.Errorf("the policy lacks %q:\n%s", want, s)
		}
	}
	// With nothing restricting the sources, the policy admits every source and
	// needs no peer for the test pod.
	open := render(t, "--set", "networkPolicy.enabled=true")
	if strings.Contains(string(mustMarshal(t, one(t, open, "NetworkPolicy"))), "from:") {
		t.Error("an open ingress rule has a from list")
	}
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := yaml.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestIngressServiceMonitorAndBudget(t *testing.T) {
	docs := render(t, "-f", filepath.Join("testdata", "hardened.yaml"))
	ing := one(t, docs, "Ingress")
	if ing == nil {
		t.Fatal("no Ingress")
	}
	if got := str(at(ing, "spec", "ingressClassName")); got != "nginx" {
		t.Errorf("ingressClassName = %q", got)
	}
	if got := str(at(ing, "spec", "rules", "0", "http", "paths", "0", "pathType")); got != "Prefix" {
		t.Errorf("pathType = %q, want the Prefix default", got)
	}
	svc := one(t, docs, "Service")
	if got := at(ing, "spec", "rules", "0", "http", "paths", "0", "backend", "service", "port", "number"); got != at(svc, "spec", "ports", "0", "port") {
		t.Errorf("the ingress backend port %v is not the service port %v", got, at(svc, "spec", "ports", "0", "port"))
	}
	if got := str(at(svc, "spec", "type")); got != "LoadBalancer" {
		t.Errorf("service type = %q", got)
	}
	sm := one(t, docs, "ServiceMonitor")
	if sm == nil {
		t.Fatal("no ServiceMonitor")
	}
	if got := str(at(sm, "spec", "endpoints", "0", "port")); got != "http" {
		t.Errorf("ServiceMonitor port = %q", got)
	}
	if got := str(at(sm, "metadata", "labels", "release")); got != "prometheus" {
		t.Errorf("ServiceMonitor labels lack the release label: %v", at(sm, "metadata", "labels"))
	}
	pdb := one(t, docs, "PodDisruptionBudget")
	if at(pdb, "spec", "minAvailable") != 2 || at(pdb, "spec", "maxUnavailable") != nil {
		t.Errorf("pdb spec = %v, want minAvailable 2 only", pdb["spec"])
	}
	// Everything the hardened set adds is selected by the same labels.
	sel := at(deployment(t, docs), "spec", "selector", "matchLabels").(obj)
	if got := at(pdb, "spec", "selector", "matchLabels"); !equal(got, sel) {
		t.Errorf("the budget selects %v, the Deployment %v", got, sel)
	}
	if got := at(svc, "spec", "selector"); !equal(got, sel) {
		t.Errorf("the service selects %v, the Deployment %v", got, sel)
	}
	if got := at(sm, "spec", "selector", "matchLabels"); !equal(got, sel) {
		t.Errorf("the ServiceMonitor selects %v, the Deployment %v", got, sel)
	}
}

func equal(a, b any) bool {
	return bytes.Equal(mustMarshalNoT(a), mustMarshalNoT(b))
}

func mustMarshalNoT(v any) []byte {
	b, _ := yaml.Marshal(v)
	return b
}

// TestTestPodIsNotSelected: the helm test pod must not carry the labels the
// Service, the budget and the network policy select, or the Service would send
// traffic to it and the policy would cut its egress.
func TestTestPodIsNotSelected(t *testing.T) {
	docs := render(t)
	pod := one(t, docs, "Pod")
	if pod == nil {
		t.Fatal("no test pod")
	}
	ann := at(pod, "metadata", "annotations").(obj)
	if ann["helm.sh/hook"] != "test" {
		t.Errorf("hook = %v", ann["helm.sh/hook"])
	}
	labels := at(pod, "metadata", "labels").(obj)
	sel := at(one(t, docs, "Service"), "spec", "selector").(obj)
	match := true
	for k, v := range sel {
		if labels[k] != v {
			match = false
		}
	}
	if match {
		t.Errorf("the test pod's labels %v satisfy the Service selector %v", labels, sel)
	}
	args := at(pod, "spec", "containers", "0", "args").([]any)
	want := []any{"health", "--url", "http://" + release + "-surfmonkey:80/health", "--timeout", "10s"}
	if !equal(args, want) {
		t.Errorf("args = %v, want %v", args, want)
	}
	if off := render(t, "--set", "tests.enabled=false"); one(t, off, "Pod") != nil {
		t.Error("the test pod is rendered with tests.enabled=false")
	}
}

func TestRolloutOnConfigChange(t *testing.T) {
	sum := func(args ...string) string {
		ann := at(deployment(t, render(t, args...)), "spec", "template", "metadata", "annotations").(obj)
		return str(ann["checksum/config"])
	}
	base := sum()
	if base == "" || base != sum() {
		t.Fatalf("checksum/config must be set and stable: %q", base)
	}
	if sum("--set", "config.sessions.max=5") == base {
		t.Error("a configuration change does not change checksum/config")
	}
	if sum("--set", "slots=9") == base {
		t.Error("changing the slots does not change checksum/config")
	}
	if got := sum("--set", "rolloutOnConfigChange=false"); got != "" {
		t.Errorf("checksum/config = %q with rolloutOnConfigChange=false", got)
	}
}

func TestSchemaRejectsMistakes(t *testing.T) {
	tests := []struct {
		name string
		set  string
		want string
	}{
		{"unknown value", "repicaCount=3", "repicaCount"},
		{"unknown config key", "config.sesions.max=3", "sesions"},
		{"wrong type", "slots=many", "/slots"},
		{"slots below one", "slots=0", "/slots"},
		{"port range", "config.server.port=70000", "/config/server/port"},
		{"duration", "config.server.requestTimeout=fast", "requestTimeout"},
		{"image variant", "image.variant=alpine", "/image/variant"},
		{"pull policy", "image.pullPolicy=Sometimes", "pullPolicy"},
		{"digest", "image.digest=latest", "/image/digest"},
		{"seccomp type", "podSecurity.seccomp.type=None", "seccomp"},
		{"root user", "podSecurity.runAsUser=0", "runAsUser"},
		{"sandbox mode", "sandbox.mode=maybe", "/sandbox/mode"},
		{"service type", "service.type=ExternalName", "/service/type"},
		{"short token secret", "keys.tokenSecret=short", "tokenSecret"},
		{"public url", "publicUrl=render.example.com", "/publicUrl"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msg := renderFails(t, "--set", tc.set)
			if !strings.Contains(msg, "schema") || !strings.Contains(msg, tc.want) {
				t.Errorf("helm template --set %s:\n%s\nwant a schema error naming %q", tc.set, msg, tc.want)
			}
		})
	}
}

// TestConflictingSettingsAreRefused: slots, publicUrl and the sandbox mode are
// written into the configuration, so setting the same key under config: with
// another value must fail instead of silently losing.
func TestConflictingSettingsAreRefused(t *testing.T) {
	tests := []struct{ name, set, want string }{
		{"slots", "config.security.maxConcurrentRequests=3", "set slots"},
		{"public url", "config.server.publicUrl=https://a.example.com,publicUrl=https://b.example.com", "set publicUrl only"},
		{"no sandbox", "config.browser.noSandbox=true", "sandbox.mode"},
		{"sandbox fallback", "config.browser.sandboxFallback=false", "sandbox.mode"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if msg := renderFails(t, "--set", tc.set); !strings.Contains(msg, tc.want) {
				t.Errorf("error does not say %q:\n%s", tc.want, msg)
			}
		})
	}
	// The same value twice is not a conflict, and a public URL given under
	// config: alone is kept.
	render(t, "--set", "config.security.maxConcurrentRequests=6")
	if cfg := serverConfig(t, render(t, "--set", "config.server.publicUrl=https://a.example.com")); cfg.Server.PublicURL != "https://a.example.com" {
		t.Errorf("publicUrl = %q", cfg.Server.PublicURL)
	}
}

func TestLintStrict(t *testing.T) {
	for _, set := range append([]string{""}, valueSets(t)...) {
		name := set
		if name == "" {
			name = "defaults"
		}
		t.Run(name, func(t *testing.T) {
			args := []string{"lint", chartDir, "--strict", "--namespace", ns}
			if set != "" {
				args = append(args, "-f", set)
			}
			out, stderr, err := helm(t, args...)
			if err != nil {
				t.Fatalf("helm %s: %v\n%s%s", strings.Join(args, " "), err, out, stderr)
			}
		})
	}
}

// notes renders NOTES.txt through a copy of the chart with a template that
// wraps it in a ConfigMap: `helm template` does not print notes.
func notes(t *testing.T, args ...string) string {
	t.Helper()
	dir := t.TempDir()
	copyDir(t, chartDir, dir)
	wrapper := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: notes\ndata:\n  notes: |\n{{ include \"surfmonkey.notes\" . | indent 4 }}\n"
	if err := os.WriteFile(filepath.Join(dir, "templates", "zz-notes.yaml"), []byte(wrapper), 0o644); err != nil {
		t.Fatal(err)
	}
	full := append([]string{"template", release, dir, "--namespace", ns, "--show-only", "templates/zz-notes.yaml"}, args...)
	out, stderr, err := helm(t, full...)
	if err != nil {
		t.Fatalf("helm %s: %v\n%s", strings.Join(full, " "), err, stderr)
	}
	docs := parse(t, out)
	return str(at(docs[0], "data", "notes"))
}

func copyDir(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.Walk(from, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dest := filepath.Join(to, rel)
		if info.IsDir() {
			return os.MkdirAll(dest, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dest, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNotes(t *testing.T) {
	def := notes(t)
	for _, want := range []string{
		"kubectl --namespace tests rollout status deployment/rel-surfmonkey",
		"port-forward service/rel-surfmonkey 9876:80",
		"get secret rel-surfmonkey-keys",
		"generated and are kept",
		"sandbox.mode=fallback",
		"helm test rel --namespace tests",
	} {
		if !strings.Contains(def, want) {
			t.Errorf("the default notes lack %q:\n%s", want, def)
		}
	}
	if strings.Contains(def, "WARNING") {
		t.Errorf("the default notes warn:\n%s", def)
	}
	anon := notes(t, "-f", filepath.Join("testdata", "everything-off.yaml"))
	if !strings.Contains(anon, "WARNING: no API keys") {
		t.Errorf("no warning about anonymous access:\n%s", anon)
	}
	hard := notes(t, "-f", filepath.Join("testdata", "hardened.yaml"))
	if !strings.Contains(hard, "https://render.example.com/") || !strings.Contains(hard, `in the "keys" entry of the Secret "surfmonkey-prod"`) {
		t.Errorf("the hardened notes:\n%s", hard)
	}
	if strings.Contains(hard, "sandbox.mode=fallback") {
		t.Errorf("the hardened notes explain the sandbox fallback although the sandbox is required:\n%s", hard)
	}
	slots := notes(t, "-f", filepath.Join("testdata", "slots-autoscaling.yaml"))
	if !strings.Contains(slots, "surfmonkey_browser_slots_in_use") {
		t.Errorf("no note about the metrics adapter:\n%s", slots)
	}
}

// TestEveryValueIsDocumented: each top-level value in values.yaml has to be
// named in the chart's documentation page, so a new value cannot ship unexplained.
func TestEveryValueIsDocumented(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(chartDir, "values.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile(filepath.Join("..", "docs", "src", "content", "docs", "deployment", "helm.md"))
	if err != nil {
		t.Fatal(err)
	}
	top := root.Content[0].Content
	if len(top) < 40 {
		t.Fatalf("only %d nodes at the top of values.yaml", len(top))
	}
	for i := 0; i < len(top); i += 2 {
		key := top[i].Value
		if !strings.Contains(string(page), "`"+key) {
			t.Errorf("values.yaml has %q, which docs/src/content/docs/deployment/helm.md does not mention", key)
		}
	}
}

// TestChartMetadata keeps Chart.yaml honest: the appVersion names an image tag
// that releases publish, and the version is a semantic one.
func TestChartMetadata(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(chartDir, "Chart.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var chart struct {
		APIVersion  string `yaml:"apiVersion"`
		Name        string `yaml:"name"`
		Version     string `yaml:"version"`
		AppVersion  string `yaml:"appVersion"`
		KubeVersion string `yaml:"kubeVersion"`
	}
	if err := yaml.Unmarshal(data, &chart); err != nil {
		t.Fatal(err)
	}
	semver := regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)
	if chart.APIVersion != "v2" || chart.Name != "surfmonkey" || !semver.MatchString(chart.Version) || !semver.MatchString(chart.AppVersion) || chart.KubeVersion == "" {
		t.Errorf("Chart.yaml = %+v", chart)
	}
}

// TestPackagedChartHoldsTheTestsButNotCIValues packages the chart and lists
// it: the helm test pod and the notes ship, the CI value sets do not.
func TestPackagedChartHoldsTheTestsButNotCIValues(t *testing.T) {
	dest := t.TempDir()
	out, stderr, err := helm(t, "package", chartDir, "--destination", dest)
	if err != nil {
		t.Fatalf("helm package: %v\n%s%s", err, out, stderr)
	}
	matches, _ := filepath.Glob(filepath.Join(dest, "*.tgz"))
	if len(matches) != 1 {
		t.Fatalf("packages = %v", matches)
	}
	listing, err := exec.Command("tar", "-tzf", matches[0]).Output()
	if err != nil {
		t.Skipf("tar is not available: %v", err)
	}
	s := string(listing)
	for _, want := range []string{"surfmonkey/templates/tests/test-health.yaml", "surfmonkey/templates/NOTES.txt", "surfmonkey/values.schema.json", "surfmonkey/values.yaml", "surfmonkey/Chart.yaml"} {
		if !strings.Contains(s, want) {
			t.Errorf("the package lacks %s:\n%s", want, s)
		}
	}
	if strings.Contains(s, "/ci/") {
		t.Errorf("the package holds CI values:\n%s", s)
	}
}
