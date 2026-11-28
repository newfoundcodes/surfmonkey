// Package deploy tests the examples in this directory against the server they
// deploy. The Terraform, Pulumi, Packer, Fly.io and Railway files are not Go,
// and the cloud accounts they need are not available to a test, so these tests
// check what can be checked without one:
//
//   - every SURFMONKEY_* name that an example sets or mentions is a setting
//     that the server reads (or a variable of its command line client), and
//     every value that an example sets loads and validates with the server's
//     own configuration loader;
//   - the probe paths exist in the API description and need no key, the ports
//     are the server's, and the timeouts leave the server the time it needs;
//   - the Terraform and the Pulumi version of an example agree on their
//     defaults and on the settings that protect the deployment;
//   - the first-boot script of the AMI gives each instance a key of its own,
//     and the server accepts it.
//
// Tests that need a tool (terraform, packer, shellcheck) skip when it is not
// installed; CI installs them. The Pulumi programs have their own tests, which
// npm runs (see the README of each).
package deploy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// read returns a file of this directory, or of the repository with a ../ path.
func read(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(rel))
	if err != nil {
		t.Fatal(err)
	}
	// A checkout on Windows can end its lines with CR LF.
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

var settingName = regexp.MustCompile(`\bSURFMONKEY_[A-Z0-9_]+\b`)

// assignment finds `NAME = "value"` (Terraform, TOML) and `NAME: "value"`
// (TypeScript) with a literal value.
var assignment = regexp.MustCompile(`\b(SURFMONKEY_[A-Z0-9_]+)\b\s*[:=]\s*"([^"\n]*)"`)

// literals returns the settings that a file gives a literal value.
func literals(src string) map[string]string {
	out := map[string]string{}
	for _, m := range assignment.FindAllStringSubmatch(src, -1) {
		out[m[1]] = m[2]
	}
	return out
}

// textual says whether the walk below reads a file: the sources and the
// documents of the examples, not what their tools generate.
func textual(name string) bool {
	switch name {
	case "Dockerfile", "surfmonkey-instance-key":
		return true
	case "package.json", "package-lock.json", "tsconfig.json", ".terraform.lock.hcl", "deploy_test.go":
		return false
	}
	switch filepath.Ext(name) {
	case ".tf", ".tftpl", ".example", ".ts", ".md", ".toml", ".json", ".hcl", ".conf", ".sh", ".yaml":
		return true
	}
	return false
}

// files lists the files of the examples that can name a setting.
func files(t *testing.T) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", ".terraform", "bin", "packer_cache":
				return filepath.SkipDir
			}
			return nil
		}
		if textual(d.Name()) {
			out = append(out, filepath.ToSlash(path))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	if len(out) < 20 {
		t.Fatalf("found only %d files in the examples: %v", len(out), out)
	}
	return out
}

// TestNamesAreSettings checks that every SURFMONKEY_* name in the examples is
// one that the server or its command line client reads, so a renamed or
// misspelled setting fails here and not as a service that ignores it.
func TestNamesAreSettings(t *testing.T) {
	known := map[string]bool{}
	for _, f := range config.Fields(config.Default()) {
		known[f.Env] = true
		known[f.Env+config.FileSuffix] = true
	}
	// What the operator commands (surfmonkey sessions list, and so on) read.
	remote := read(t, "../cmd/surfmonkey/remote.go")
	for _, name := range []string{"SURFMONKEY_URL", "SURFMONKEY_API_KEY", "SURFMONKEY_ADMIN_KEY"} {
		if !strings.Contains(remote, `"`+name+`"`) {
			t.Fatalf("the command line client no longer reads %s: update the examples that mention it", name)
		}
		known[name] = true
	}
	// The inputs of the build script and the test hooks of the first-boot
	// script: variables of those scripts, not settings of the server.
	hooks := map[string][]string{
		"packer/aws/surfmonkey.pkr.hcl":            {"SURFMONKEY_VERSION", "SURFMONKEY_DEB_SHA256"},
		"packer/aws/provision.sh":                  {"SURFMONKEY_VERSION", "SURFMONKEY_DEB_SHA256", "SURFMONKEY_FILES"},
		"packer/aws/files/surfmonkey-instance-key": {"SURFMONKEY_ETC"},
	}
	seen := 0
	for _, rel := range files(t) {
		allowed := map[string]bool{}
		for _, name := range hooks[rel] {
			allowed[name] = true
		}
		for _, name := range settingName.FindAllString(read(t, rel), -1) {
			seen++
			if !known[name] && !allowed[name] {
				t.Errorf("%s names %s, which is not a setting of Surfmonkey", rel, name)
			}
		}
	}
	if seen < 40 {
		t.Fatalf("found only %d settings in the examples: the scan is not reading them", seen)
	}
}

// settingFiles are the files that give settings a literal value.
var settingFiles = []string{
	"terraform/aws-ec2/main.tf",
	"terraform/gcp-cloud-run/main.tf",
	"pulumi/aws-ec2/program.ts",
	"pulumi/gcp-cloud-run/program.ts",
	"fly/fly.toml",
}

// apply loads the settings as the server does, from the environment, and
// validates the result.
func apply(t *testing.T, rel string, env map[string]string) *config.Config {
	t.Helper()
	cfg := config.Default()
	err := config.ApplyEnvFunc(cfg, func(name string) (string, bool) {
		v, ok := env[name]
		return v, ok
	})
	if err != nil {
		t.Fatalf("%s: the server refuses its settings: %v", rel, err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("%s: the settings do not validate: %v", rel, err)
	}
	return cfg
}

// TestValuesLoadAndValidate gives the server the literal values the examples
// set, with the example's own number of slots, and checks it accepts them.
func TestValuesLoadAndValidate(t *testing.T) {
	for _, rel := range settingFiles {
		env := literals(read(t, rel))
		if len(env) == 0 {
			t.Fatalf("%s sets no setting with a literal value: the scan is not reading it", rel)
		}
		env["SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS"] = "6"
		cfg := apply(t, rel, env)
		for name, want := range env {
			if strings.HasSuffix(name, "_ARGS") {
				found := false
				for _, a := range cfg.Browser.Args {
					found = found || a == want
				}
				if !found {
					t.Errorf("%s: %s=%s did not reach browser.args (%v)", rel, name, want, cfg.Browser.Args)
				}
			}
		}
	}
}

// Cloud Run sends SIGTERM and kills the instance this long after. It is a
// fixed property of the platform: see the comment in the Terraform example.
const cloudRunGrace = 10 * time.Second

// TestCloudRunFitsThePlatform checks the settings that exist for Cloud Run's
// sake: the server finishes its shutdown before Cloud Run kills it, a request
// outlives the longest operation the server allows, one request takes one
// browser slot, and the /dev/shm guard is off because /dev/shm cannot be sized.
func TestCloudRunFitsThePlatform(t *testing.T) {
	def := config.Default()
	for _, rel := range []string{"terraform/gcp-cloud-run/main.tf", "pulumi/gcp-cloud-run/program.ts"} {
		cfg := apply(t, rel, literals(read(t, rel)))
		if got := cfg.Server.ShutdownTimeout.Std(); got <= 0 || got >= cloudRunGrace {
			t.Errorf("%s: server.shutdownTimeout is %v, but Cloud Run kills the instance %v after SIGTERM", rel, got, cloudRunGrace)
		}
		if cfg.Limits.Guards.MinFreeShmBytes != 0 {
			t.Errorf("%s: limits.guards.minFreeShmBytes is %d: with --disable-dev-shm-usage the guard watches a directory Chromium does not use", rel, cfg.Limits.Guards.MinFreeShmBytes)
		}
		hasFlag := false
		for _, a := range cfg.Browser.Args {
			hasFlag = hasFlag || a == "--disable-dev-shm-usage"
		}
		if !hasFlag {
			t.Errorf("%s: browser.args lacks --disable-dev-shm-usage: %v", rel, cfg.Browser.Args)
		}
	}
	timeout, err := strconv.Atoi(tfDefault(t, read(t, "terraform/gcp-cloud-run/variables.tf"), "request_timeout_seconds"))
	if err != nil {
		t.Fatal(err)
	}
	if time.Duration(timeout)*time.Second <= def.Limits.MaxOperationTimeout.Std() {
		t.Errorf("request_timeout_seconds is %d, which does not outlast limits.maxOperationTimeout (%v): Cloud Run would cut a long operation off before the server does", timeout, def.Limits.MaxOperationTimeout.Std())
	}
	main := read(t, "terraform/gcp-cloud-run/main.tf")
	for _, want := range []string{"max_instance_request_concurrency = var.slots", "SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS = tostring(var.slots)"} {
		if !strings.Contains(squeeze(main), squeeze(want)) {
			t.Errorf("terraform/gcp-cloud-run/main.tf does not say %q: one request per browser slot", want)
		}
	}
}

// squeeze collapses runs of white space, so that aligned assignments compare.
func squeeze(s string) string { return strings.Join(strings.Fields(s), " ") }

// openAPI is the part of the API description that the probes need.
type openAPI struct {
	Paths map[string]map[string]struct {
		Security []map[string]any `json:"security"`
	} `json:"paths"`
}

// probes returns the paths of the API description that need no key.
func probes(t *testing.T) map[string]bool {
	t.Helper()
	var doc openAPI
	if err := json.Unmarshal([]byte(read(t, "../docs/public/openapi.json")), &doc); err != nil {
		t.Fatal(err)
	}
	open := map[string]bool{}
	for path, ops := range doc.Paths {
		get, ok := ops["get"]
		if ok && len(get.Security) == 1 && len(get.Security[0]) == 0 {
			open[path] = true
		}
	}
	for _, want := range []string{"/livez", "/readyz", "/health"} {
		if !open[want] {
			t.Fatalf("%s is not an endpoint that needs no key in the API description", want)
		}
	}
	return open
}

var probePath = regexp.MustCompile(`"(/(?:livez|readyz|health))"`)

// TestProbesAndPorts checks that every health check in the examples is a path
// the server serves without a key, and that every port is the server's.
func TestProbesAndPorts(t *testing.T) {
	open := probes(t)
	port := config.Default().Server.Port
	for _, rel := range []string{
		"terraform/gcp-cloud-run/main.tf", "pulumi/gcp-cloud-run/program.ts", "fly/fly.toml", "railway/railway.json",
	} {
		found := probePath.FindAllStringSubmatch(read(t, rel), -1)
		if len(found) == 0 {
			t.Errorf("%s has no health check", rel)
		}
		for _, m := range found {
			if !open[m[1]] {
				t.Errorf("%s checks %s, which is not served without a key", rel, m[1])
			}
		}
	}
	// What a probe on /readyz and a probe on /livez are for.
	for _, rel := range []string{"terraform/gcp-cloud-run/main.tf", "pulumi/gcp-cloud-run/program.ts"} {
		src := read(t, rel)
		for _, want := range []string{`"/readyz"`, `"/livez"`} {
			if !strings.Contains(src, want) {
				t.Errorf("%s lacks a probe on %s", rel, want)
			}
		}
	}

	ports := map[string]*regexp.Regexp{
		"terraform/gcp-cloud-run/main.tf":      regexp.MustCompile(`(?m)^\s*port\s*=\s*(\d+)\s*$`),
		"pulumi/gcp-cloud-run/program.ts":      regexp.MustCompile(`const port = (\d+);`),
		"fly/fly.toml":                         regexp.MustCompile(`internal_port\s*=\s*(\d+)`),
		"railway/Dockerfile":                   regexp.MustCompile(`ENV PORT=(\d+)`),
		"terraform/aws-ec2/variables.tf":       regexp.MustCompile(`(?s)variable "port" \{.*?default\s*=\s*(\d+)`),
		"pulumi/aws-ec2/settings.ts":           regexp.MustCompile(`config\.getNumber\("port"\) \?\? (\d+)`),
		"pulumi/gcp-cloud-run/settings.ts":     regexp.MustCompile(`0\.0\.0\.0:(\d+)`),
		"terraform/gcp-cloud-run/variables.tf": regexp.MustCompile(`0\.0\.0\.0:(\d+)`),
	}
	for rel, re := range ports {
		m := re.FindStringSubmatch(read(t, rel))
		if m == nil {
			t.Errorf("%s: no port found", rel)
			continue
		}
		if got, _ := strconv.Atoi(m[1]); got != port {
			t.Errorf("%s: port %d, but the server listens on %d by default", rel, got, port)
		}
	}
	image := read(t, "../packaging/docker/config.yaml")
	if !strings.Contains(image, "port: "+strconv.Itoa(port)) || !strings.Contains(image, "host: 0.0.0.0") {
		t.Errorf("the image no longer listens on 0.0.0.0:%d, which the platform examples rely on", port)
	}
	if !strings.Contains(read(t, "railway/Dockerfile"), "EXPOSE "+strconv.Itoa(port)) {
		t.Errorf("railway/Dockerfile does not expose port %d", port)
	}
}

// tomlValues reads the `key = value` lines of a TOML file into a map keyed by
// "table.key". It understands what fly.toml uses (tables, arrays of tables,
// strings and integers) and nothing else; CI parses the file with a TOML
// parser.
func tomlValues(src string) map[string]string {
	out := map[string]string{}
	table := ""
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "["):
			table = strings.Trim(line, "[]") + "."
		default:
			if k, v, ok := strings.Cut(line, "="); ok {
				out[table+strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
			}
		}
	}
	return out
}

// TestFlyConfig checks fly.toml against the server: the image is the
// project's, the app gets SIGTERM and the time to use it, a Machine is never
// stopped, and the load balancer's soft limit is the number of browser slots.
func TestFlyConfig(t *testing.T) {
	src := read(t, "fly/fly.toml")
	v := tomlValues(src)
	if v["kill_signal"] != "SIGTERM" {
		t.Errorf("kill_signal is %q: Surfmonkey drains on SIGTERM", v["kill_signal"])
	}
	kill, err := strconv.Atoi(v["kill_timeout"])
	if err != nil {
		t.Fatalf("kill_timeout %q is not a whole number of seconds: %v", v["kill_timeout"], err)
	}
	def := config.Default()
	if time.Duration(kill)*time.Second <= def.Server.ShutdownTimeout.Std() || kill > 300 {
		t.Errorf("kill_timeout is %d s: it has to outlast server.shutdownTimeout (%v) and Fly allows 300 s at most", kill, def.Server.ShutdownTimeout.Std())
	}
	if !regexp.MustCompile(`^ghcr\.io/newfoundcodes/surfmonkey:\d+\.\d+\.\d+$`).MatchString(v["build.image"]) {
		t.Errorf("build.image is %q: want the project's image with a pinned release tag", v["build.image"])
	}
	if v["http_service.auto_stop_machines"] != "off" {
		t.Errorf("auto_stop_machines is %q: a stopped Machine loses its sessions and jobs", v["http_service.auto_stop_machines"])
	}
	if n, _ := strconv.Atoi(v["http_service.min_machines_running"]); n < 1 {
		t.Errorf("min_machines_running is %q: want at least 1", v["http_service.min_machines_running"])
	}
	if v["http_service.concurrency.type"] != "requests" {
		t.Errorf("the concurrency type is %q: browser slots count requests", v["http_service.concurrency.type"])
	}
	soft, _ := strconv.Atoi(v["http_service.concurrency.soft_limit"])
	hard, _ := strconv.Atoi(v["http_service.concurrency.hard_limit"])
	slots, _ := strconv.Atoi(v["env.SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS"])
	if soft < 1 || soft != slots || hard < soft {
		t.Errorf("soft_limit %d, hard_limit %d and %d browser slots: the soft limit is the number of slots, and the hard limit is not below it", soft, hard, slots)
	}
	if v["http_service.checks.path"] != "/readyz" || v["http_service.checks.method"] != "GET" {
		t.Errorf("the health check is %s %s: want GET /readyz", v["http_service.checks.method"], v["http_service.checks.path"])
	}
	if !strings.Contains(src, "[[vm]]") || v["vm.memory"] == "" {
		t.Errorf("fly.toml sizes no Machine: Chromium wants memory (about 1.5 GiB a slot)")
	}
}

// TestRailwayConfig checks railway.json and its Dockerfile.
func TestRailwayConfig(t *testing.T) {
	var cfg struct {
		Schema string `json:"$schema"`
		Build  struct {
			Builder        string `json:"builder"`
			DockerfilePath string `json:"dockerfilePath"`
		} `json:"build"`
		Deploy struct {
			HealthcheckPath         string `json:"healthcheckPath"`
			HealthcheckTimeout      int    `json:"healthcheckTimeout"`
			RestartPolicyType       string `json:"restartPolicyType"`
			RestartPolicyMaxRetries int    `json:"restartPolicyMaxRetries"`
		} `json:"deploy"`
	}
	dec := json.NewDecoder(strings.NewReader(read(t, "railway/railway.json")))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Schema != "https://railway.com/railway.schema.json" {
		t.Errorf("$schema is %q", cfg.Schema)
	}
	if cfg.Build.Builder != "DOCKERFILE" {
		t.Errorf("builder is %q: this directory builds its Dockerfile", cfg.Build.Builder)
	}
	if _, err := os.Stat(filepath.Join("railway", filepath.FromSlash(cfg.Build.DockerfilePath))); err != nil {
		t.Errorf("dockerfilePath %q: %v", cfg.Build.DockerfilePath, err)
	}
	if !probes(t)[cfg.Deploy.HealthcheckPath] {
		t.Errorf("healthcheckPath %q is not served without a key", cfg.Deploy.HealthcheckPath)
	}
	// /readyz waits for the browser: the check has to allow for the first start.
	if cfg.Deploy.HealthcheckTimeout < 60 {
		t.Errorf("healthcheckTimeout is %d s: a first start unpacks and launches Chromium", cfg.Deploy.HealthcheckTimeout)
	}
	switch cfg.Deploy.RestartPolicyType {
	case "ON_FAILURE", "ALWAYS", "NEVER":
	default:
		t.Errorf("restartPolicyType is %q", cfg.Deploy.RestartPolicyType)
	}
	if cfg.Deploy.RestartPolicyType != "ON_FAILURE" && cfg.Deploy.RestartPolicyMaxRetries != 0 {
		t.Errorf("restartPolicyMaxRetries only applies to ON_FAILURE")
	}

	docker := read(t, "railway/Dockerfile")
	from := regexp.MustCompile(`(?m)^ARG IMAGE_TAG=(\d+\.\d+\.\d+)\nFROM ghcr\.io/newfoundcodes/surfmonkey:\$\{IMAGE_TAG\}$`)
	if !from.MatchString(docker) {
		t.Errorf("railway/Dockerfile does not build FROM the project's image with a pinned IMAGE_TAG")
	}
}

// TestImageNameAndPackageName checks that the examples name the release
// artifacts the way the release builds them.
func TestImageNameAndPackageName(t *testing.T) {
	// The Helm chart is built from the same image.
	values := read(t, "../charts/surfmonkey/values.yaml")
	if !regexp.MustCompile(`(?m)^\s*repository:\s*ghcr\.io/newfoundcodes/surfmonkey\s*$`).MatchString(values) {
		t.Fatal("the chart no longer uses ghcr.io/newfoundcodes/surfmonkey: update the examples")
	}
	for _, rel := range []string{"terraform/gcp-cloud-run/main.tf", "pulumi/gcp-cloud-run/program.ts", "fly/fly.toml", "railway/Dockerfile"} {
		if !strings.Contains(read(t, rel), "ghcr.io/newfoundcodes/surfmonkey:") {
			t.Errorf("%s does not name ghcr.io/newfoundcodes/surfmonkey:<tag>", rel)
		}
	}

	// surfmonkey_<version>-1_<architecture>.deb is what nfpm names the package
	// (release 1: packaging/nfpm.yaml), and what the release notes install (the
	// release workflow writes them from tools/release/notes.md.tmpl).
	if !strings.Contains(read(t, "../tools/release/notes.md.tmpl"), `surfmonkey_{{.Version}}-1_amd64.deb`) {
		t.Fatal("the release notes no longer name the package surfmonkey_<version>-1_<arch>.deb: update the examples")
	}
	name := map[string]*regexp.Regexp{
		"terraform/aws-ec2/main.tf": regexp.MustCompile(`releases/download/v\$\{var\.surfmonkey_version\}/surfmonkey_\$\{var\.surfmonkey_version\}-1_\$\{var\.architecture\}\.deb`),
		"pulumi/aws-ec2/program.ts": regexp.MustCompile(`releases/download/v\$\{s\.surfmonkeyVersion\}/surfmonkey_\$\{s\.surfmonkeyVersion\}-1_\$\{s\.architecture\}\.deb`),
		"packer/aws/provision.sh":   regexp.MustCompile(`deb="surfmonkey_\$\{SURFMONKEY_VERSION\}-1_\$\{arch\}\.deb"`),
	}
	for rel, re := range name {
		if !re.MatchString(read(t, rel)) {
			t.Errorf("%s does not download surfmonkey_<version>-1_<arch>.deb from the release v<version>", rel)
		}
	}
	if !strings.Contains(read(t, "packer/aws/provision.sh"), `releases/download/v${SURFMONKEY_VERSION}`) {
		t.Errorf("packer/aws/provision.sh does not read the release v<version>")
	}
	// The cosign identity of SHA256SUMS is the release workflow, which the
	// README tells the reader to verify with.
	if !strings.Contains(read(t, "../.github/workflows/manifests.yml"), "/.github/workflows/release.yml@refs/tags/v${VERSION}") {
		t.Errorf("the release workflow is no longer the signer of SHA256SUMS the examples tell the reader to verify")
	}
}

// ---- the Terraform and Pulumi twins ----

// tfDefault returns the default of a Terraform variable, without quotes.
func tfDefault(t *testing.T, src, name string) string {
	t.Helper()
	block := regexp.MustCompile(`(?s)variable "` + regexp.QuoteMeta(name) + `" \{(.*?)\n\}`).FindStringSubmatch(src)
	if block == nil {
		t.Fatalf("no variable %q", name)
	}
	def := regexp.MustCompile(`(?m)^\s*default\s*=\s*(.+?)\s*$`).FindStringSubmatch(block[1])
	if def == nil {
		t.Fatalf("variable %q has no default", name)
	}
	return strings.Trim(def[1], `"`)
}

// pulumiDefault returns the default of a Pulumi configuration key, without quotes.
func pulumiDefault(t *testing.T, src, key string) string {
	t.Helper()
	m := regexp.MustCompile(`config\.get(?:Number|Boolean)?\("` + regexp.QuoteMeta(key) + `"\) \?\? ([^;,\n]+)`).FindStringSubmatch(src)
	if m == nil {
		t.Fatalf("no configuration key %q with a default", key)
	}
	return strings.Trim(strings.TrimSpace(m[1]), `"`)
}

// TestTwinsAgreeOnDefaults compares what a Terraform variable and the Pulumi
// key of the same name default to.
func TestTwinsAgreeOnDefaults(t *testing.T) {
	twins := []struct {
		dir, pulumi string
		keys        [][2]string // Terraform variable, Pulumi key
	}{
		{
			dir: "terraform/aws-ec2", pulumi: "pulumi/aws-ec2",
			keys: [][2]string{
				{"slots", "slots"}, {"port", "port"}, {"instance_type", "instanceType"}, {"root_volume_gb", "rootVolumeGb"},
				{"architecture", "architecture"}, {"enable_ssm", "enableSsm"}, {"associate_public_ip", "associatePublicIp"},
				{"name", "name"},
			},
		},
		{
			dir: "terraform/gcp-cloud-run", pulumi: "pulumi/gcp-cloud-run",
			keys: [][2]string{
				{"slots", "slots"}, {"cpu", "cpu"}, {"memory", "memory"}, {"min_instances", "minInstances"},
				{"max_instances", "maxInstances"}, {"request_timeout_seconds", "requestTimeoutSeconds"},
				{"allow_unauthenticated", "allowUnauthenticated"}, {"proxy_ghcr_in_artifact_registry", "proxyGhcrInArtifactRegistry"},
				{"enable_apis", "enableApis"}, {"deletion_protection", "deletionProtection"}, {"name", "name"},
				{"region", "region"},
			},
		},
	}
	for _, tw := range twins {
		variables := read(t, tw.dir+"/variables.tf")
		settings := read(t, tw.pulumi+"/settings.ts")
		for _, k := range tw.keys {
			tf := tfDefault(t, variables, k[0])
			var ps string
			if k[1] == "region" && strings.Contains(tw.pulumi, "aws") {
				continue
			}
			ps = pulumiDefault(t, settings, k[1])
			if tf != ps {
				t.Errorf("%s: variable %s defaults to %q, but %s: %s to %q", tw.dir, k[0], tf, tw.pulumi, k[1], ps)
			}
		}
	}

	// The region of the AWS twin is a stack setting in Pulumi.yaml.
	var project struct {
		Config map[string]struct {
			Value   any `yaml:"value"`
			Default any `yaml:"default"`
		} `yaml:"config"`
	}
	if err := yaml.Unmarshal([]byte(read(t, "pulumi/aws-ec2/Pulumi.yaml")), &project); err != nil {
		t.Fatal(err)
	}
	if got, want := project.Config["aws:region"].Value, tfDefault(t, read(t, "terraform/aws-ec2/variables.tf"), "region"); got != want {
		t.Errorf("pulumi/aws-ec2/Pulumi.yaml sets aws:region to %v, but the Terraform region defaults to %s", got, want)
	}
}

// TestTwinsAgreeOnSettings compares the settings that the two versions of an
// example give the service, and the properties that protect the deployment.
func TestTwinsAgreeOnSettings(t *testing.T) {
	for _, pair := range [][2]string{
		{"terraform/aws-ec2/main.tf", "pulumi/aws-ec2/program.ts"},
		{"terraform/gcp-cloud-run/main.tf", "pulumi/gcp-cloud-run/program.ts"},
	} {
		tf, ps := literals(read(t, pair[0])), literals(read(t, pair[1]))
		if len(tf) == 0 || len(ps) == 0 {
			t.Fatalf("%s and %s set no setting with a literal value: the scan is not reading them", pair[0], pair[1])
		}
		if !mapsEqual(tf, ps) {
			t.Errorf("%s sets %v, but %s sets %v", pair[0], tf, pair[1], ps)
		}
	}

	// Spelled once the Terraform way and once the Pulumi way.
	protect := []struct{ what, tf, pulumi, dir string }{
		{"IMDSv2 only", `http_tokens\s*=\s*"required"`, `httpTokens: "required"`, "aws-ec2"},
		{"one metadata hop", `http_put_response_hop_limit\s*=\s*1\b`, `httpPutResponseHopLimit: 1\b`, "aws-ec2"},
		{"an encrypted root volume", `encrypted\s*=\s*true`, `encrypted: true`, "aws-ec2"},
		{"a gp3 root volume", `volume_type\s*=\s*"gp3"`, `volumeType: "gp3"`, "aws-ec2"},
		{"user data that replaces the instance", `user_data_replace_on_change\s*=\s*true`, `userDataReplaceOnChange: true`, "aws-ec2"},
		{"Canonical's images", `099720109477`, `099720109477`, "aws-ec2"},
		{"Ubuntu 24.04", `ubuntu-noble-24\.04-\$\{var\.architecture\}-server`, `ubuntu-noble-24\.04-\$\{s\.architecture\}-server`, "aws-ec2"},
		{"Session Manager's policy", `policy/AmazonSSMManagedInstanceCore`, `policy/AmazonSSMManagedInstanceCore`, "aws-ec2"},
		{"one ingress rule a CIDR", `ip_protocol\s*=\s*"tcp"`, `ipProtocol: "tcp"`, "aws-ec2"},
		{"a 40 character key", `length\s*=\s*40`, `length: 40`, "aws-ec2"},
		{"the second generation", `execution_environment\s*=\s*"EXECUTION_ENVIRONMENT_GEN2"`, `executionEnvironment: "EXECUTION_ENVIRONMENT_GEN2"`, "gcp-cloud-run"},
		{"CPU kept between requests", `cpu_idle\s*=\s*false`, `cpuIdle: false`, "gcp-cloud-run"},
		{"startup CPU boost", `startup_cpu_boost\s*=\s*true`, `startupCpuBoost: true`, "gcp-cloud-run"},
		{"session affinity", `session_affinity\s*=\s*true`, `sessionAffinity: true`, "gcp-cloud-run"},
		{"one request per slot", `max_instance_request_concurrency\s*=\s*var\.slots`, `maxInstanceRequestConcurrency: s\.slots`, "gcp-cloud-run"},
		{"the key from Secret Manager", `secret_key_ref`, `secretKeyRef`, "gcp-cloud-run"},
		{"reachable from outside by default", `INGRESS_TRAFFIC_ALL`, `INGRESS_TRAFFIC_ALL`, "gcp-cloud-run"},
		{"invoker role", `roles/run\.invoker`, `roles/run\.invoker`, "gcp-cloud-run"},
		{"secret accessor role", `roles/secretmanager\.secretAccessor`, `roles/secretmanager\.secretAccessor`, "gcp-cloud-run"},
		{"the ghcr.io remote repository", `uri\s*=\s*"https://ghcr\.io"`, `uri: "https://ghcr\.io"`, "gcp-cloud-run"},
		{"the image through the remote repository", `-docker\.pkg\.dev/\$\{var\.project_id\}/\$\{var\.name\}-ghcr/newfoundcodes/surfmonkey:`, `-docker\.pkg\.dev/\$\{s\.projectId\}/\$\{s\.name\}-ghcr/newfoundcodes/surfmonkey:`, "gcp-cloud-run"},
		{"the three APIs", `"run\.googleapis\.com", "secretmanager\.googleapis\.com", "artifactregistry\.googleapis\.com"`, `\["run", "secretmanager", "artifactregistry"\]`, "gcp-cloud-run"},
	}
	for _, p := range protect {
		tf := read(t, "terraform/"+p.dir+"/main.tf")
		ps := read(t, "pulumi/"+p.dir+"/program.ts")
		if !regexp.MustCompile(p.tf).MatchString(tf) {
			t.Errorf("terraform/%s/main.tf lacks %s (%s)", p.dir, p.what, p.tf)
		}
		if !regexp.MustCompile(p.pulumi).MatchString(ps) {
			t.Errorf("pulumi/%s/program.ts lacks %s (%s)", p.dir, p.what, p.pulumi)
		}
	}

	// The probes carry the same timings.
	for _, kind := range []struct{ tf, ps string }{{"startup_probe", "startupProbe"}, {"liveness_probe", "livenessProbe"}} {
		tf := regexp.MustCompile(`(?s)` + kind.tf + ` \{.*?path\s*=\s*"([^"]+)".*?period_seconds\s*=\s*(\d+)\s+timeout_seconds\s*=\s*(\d+)\s+failure_threshold\s*=\s*(\d+)`).
			FindStringSubmatch(read(t, "terraform/gcp-cloud-run/main.tf"))
		ps := regexp.MustCompile(`(?s)` + kind.ps + `: \{\s*httpGet: \{ path: "([^"]+)", port \},\s*periodSeconds: (\d+),\s*timeoutSeconds: (\d+),\s*failureThreshold: (\d+)`).
			FindStringSubmatch(read(t, "pulumi/gcp-cloud-run/program.ts"))
		if tf == nil || ps == nil {
			t.Fatalf("the %s of the Cloud Run examples was not found (terraform %v, pulumi %v)", kind.tf, tf != nil, ps != nil)
		}
		if strings.Join(tf[1:], " ") != strings.Join(ps[1:], " ") {
			t.Errorf("%s: terraform has path, period, timeout and threshold %v, pulumi has %v", kind.tf, tf[1:], ps[1:])
		}
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || v != w {
			return false
		}
	}
	return true
}

// TestCloudInitAgrees checks that the user data of the Terraform template and
// of the Pulumi program write the same files, in the order the AMI relies on.
func TestCloudInitAgrees(t *testing.T) {
	tf := read(t, "terraform/aws-ec2/cloud-init.yaml.tftpl")
	ps := read(t, "pulumi/aws-ec2/cloud-init.ts")
	for _, want := range []string{
		"#cloud-config",
		"/etc/systemd/system/surfmonkey.service.d/10-cloud.conf",
		"EnvironmentFile=/etc/surfmonkey/cloud.env",
		"/etc/surfmonkey/cloud.env",
		`permissions: "0600"`,
		"command -v surfmonkey",
		"curl -fsSL --retry 5 -o /tmp/surfmonkey.deb",
		"sha256sum -c -",
		"DEBIAN_FRONTEND=noninteractive apt-get install -y /tmp/surfmonkey.deb",
		"systemctl daemon-reload",
		"systemctl enable surfmonkey",
		"systemctl restart surfmonkey",
	} {
		if !strings.Contains(tf, want) {
			t.Errorf("the Terraform cloud-config lacks %q", want)
		}
		if !strings.Contains(ps, want) {
			t.Errorf("the Pulumi cloud-config lacks %q", want)
		}
	}

	// systemd reads the EnvironmentFile lines of a unit and then of its
	// drop-ins in the order of the drop-ins' names, and a later file wins:
	// the package's defaults, then the instance's own key (the AMI), then what
	// user data sets (the examples).
	unit := read(t, "../packaging/linux/surfmonkey.service")
	if !strings.Contains(unit, "EnvironmentFile=-/etc/default/surfmonkey") {
		t.Errorf("the packaged unit no longer reads /etc/default/surfmonkey first")
	}
	instance := read(t, "packer/aws/files/05-instance.conf")
	if !strings.Contains(instance, "EnvironmentFile=-/etc/surfmonkey/instance.env") {
		t.Errorf("05-instance.conf does not load /etc/surfmonkey/instance.env")
	}
	if strings.Compare("05-instance.conf", "10-cloud.conf") >= 0 {
		t.Fatal("the instance's drop-in has to sort before the cloud drop-in")
	}
	provision := read(t, "packer/aws/provision.sh")
	for _, want := range []string{
		`05-instance.conf" /etc/systemd/system/surfmonkey.service.d/05-instance.conf`,
		"/var/lib/cloud/scripts/per-instance/10-surfmonkey-key",
		"systemctl enable surfmonkey",
		"/readyz",
		"/api/v1/screenshot?url=",
		"/api/v1/system/info",
	} {
		if !strings.Contains(provision, want) {
			t.Errorf("packer/aws/provision.sh lacks %q", want)
		}
	}
	// What the smoke test calls has to be in the API description.
	var doc openAPI
	if err := json.Unmarshal([]byte(read(t, "../docs/public/openapi.json")), &doc); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/screenshot", "/api/v1/system/info"} {
		if _, ok := doc.Paths[path]["get"]; !ok {
			t.Errorf("the AMI's smoke test calls GET %s, which the API description lacks", path)
		}
	}
}

// ---- the first-boot script of the AMI ----

// bootEnv parses the NAME=value lines of the file the script writes.
func bootEnv(t *testing.T, path string) map[string]string {
	t.Helper()
	env := map[string]string{}
	for _, line := range strings.Split(read(t, path), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("%s: %q is not NAME=value", path, line)
		}
		env[k] = v
	}
	return env
}

// firstBoot runs the per-instance script in a temporary directory, with a
// systemctl that records what it is asked.
func firstBoot(t *testing.T) (envFile, calls string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the first-boot script is for Linux")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	script, err := filepath.Abs("packer/aws/files/surfmonkey-instance-key")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	etc := filepath.Join(dir, "etc-surfmonkey")
	calls = filepath.Join(dir, "calls")
	fake := filepath.Join(dir, "systemctl")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \"$@\" >>\""+calls+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(sh, script)
	cmd.Env = append(os.Environ(), "SURFMONKEY_ETC="+etc, "SYSTEMCTL="+fake)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("the first-boot script failed: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "/etc/surfmonkey/instance.env") && !strings.Contains(out.String(), etc) {
		t.Errorf("the script does not say where the key is: %q", out.String())
	}
	entries, err := os.ReadDir(etc)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "instance.env" {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("the script leaves %v in the directory: want only instance.env, with no temporary file", names)
	}
	return filepath.Join(etc, "instance.env"), calls
}

// TestFirstBootKey checks what an instance launched from the AMI gets: a key
// of 256 random bits that only root can read, a listener on every interface,
// a restart of the service, and a configuration the server accepts.
func TestFirstBootKey(t *testing.T) {
	envFile, calls := firstBoot(t)
	info, err := os.Stat(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("instance.env has mode %v: the key is for root alone", info.Mode().Perm())
	}
	env := bootEnv(t, envFile)
	key := env["SURFMONKEY_SECURITY_API_KEYS"]
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(key) {
		t.Errorf("the key %q is not 64 hexadecimal digits", key)
	}
	if env["SURFMONKEY_SERVER_HOST"] != "0.0.0.0" || len(env) != 2 {
		t.Errorf("the file sets %v: want the key and the listener address", env)
	}
	cfg := apply(t, "the first-boot file", env)
	if len(cfg.Security.APIKeys) != 1 || cfg.Security.APIKeys[0] != key || cfg.Server.Host != "0.0.0.0" {
		t.Errorf("the server reads keys %v and host %q from the file", cfg.Security.APIKeys, cfg.Server.Host)
	}
	if got := strings.TrimSpace(read(t, calls)); got != "restart surfmonkey" {
		t.Errorf("systemctl was run as %q: want restart surfmonkey", got)
	}

	// Two instances from one image never share a key.
	other, _ := firstBoot(t)
	if bootEnv(t, other)["SURFMONKEY_SECURITY_API_KEYS"] == key {
		t.Errorf("two runs of the first-boot script made the same key")
	}
}

// ---- tools ----

// tool finds a binary, or skips the test. The variable names another one.
func tool(t *testing.T, name, variable string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the formatting of the examples is checked on Linux, where their line endings are the repository's")
	}
	if p := os.Getenv(variable); p != "" {
		return p
	}
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s is not installed; set %s to run this test", name, variable)
	}
	return p
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Errorf("%s %s: %v\n%s", filepath.Base(name), strings.Join(args, " "), err, out.String())
			return
		}
		t.Fatal(err)
	}
}

func TestTerraformFormat(t *testing.T) {
	run(t, tool(t, "terraform", "TERRAFORM_BIN"), "fmt", "-check", "-diff", "-recursive", "terraform")
}

func TestPackerFormat(t *testing.T) {
	run(t, tool(t, "packer", "PACKER_BIN"), "fmt", "-check", "-diff", "packer/aws")
}

func TestShellScripts(t *testing.T) {
	run(t, tool(t, "shellcheck", "SHELLCHECK_BIN"), "-x", "packer/aws/provision.sh", "packer/aws/files/surfmonkey-instance-key")
}
