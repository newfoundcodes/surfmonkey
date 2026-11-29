package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSecretProviders(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	keysFile := write("keys.txt", "key-one-0123456789\nkey-two-0123456789\n")
	pwFile := write("redis.pw", "  hunter2-hunter2  \n")
	// The exec provider runs a program, and a script with a shebang is not one on Windows.
	script := ""
	if runtime.GOOS != "windows" {
		script = write("vault.sh", "#!/bin/sh\necho \"$1-from-exec-0123456789\"\n")
		if err := os.Chmod(script, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := Default()
	cfg.Security.APIKeys = []string{"plain-key-0123456789", "file:" + keysFile}
	cfg.Security.RateLimit.Redis.Password = "file:" + pwFile
	cfg.Security.Tenants = []TenantConfig{{Name: "acme", Keys: []string{"file:" + keysFile}}}
	if script != "" {
		cfg.Security.AdminKeys = []string{"exec:" + script + " admin"}
		cfg.Security.Keys = []KeyConfig{{Name: "ci", Key: "exec:" + script + " ci"}}
		cfg.Jobs.Results.S3.SecretKey = "exec:" + script + " s3"
	}
	cfg.Server.Host = "file:" + pwFile // not a secret field: untouched
	if err := ResolveSecrets(cfg); err != nil {
		t.Fatal(err)
	}
	if strings.Join(cfg.Security.APIKeys, ",") != "plain-key-0123456789,key-one-0123456789,key-two-0123456789" {
		t.Fatalf("api keys: %v", cfg.Security.APIKeys)
	}
	if script != "" && (cfg.Security.AdminKeys[0] != "admin-from-exec-0123456789" || cfg.Security.Keys[0].Key != "ci-from-exec-0123456789" || cfg.Jobs.Results.S3.SecretKey != "s3-from-exec-0123456789") {
		t.Fatalf("exec providers: %v %v %v", cfg.Security.AdminKeys, cfg.Security.Keys[0].Key, cfg.Jobs.Results.S3.SecretKey)
	}
	if cfg.Security.RateLimit.Redis.Password != "hunter2-hunter2" || len(cfg.Security.Tenants[0].Keys) != 2 {
		t.Fatalf("file providers: %q %v", cfg.Security.RateLimit.Redis.Password, cfg.Security.Tenants[0].Keys)
	}
	if cfg.Server.Host != "file:"+pwFile {
		t.Fatal("non-secret field was resolved")
	}
	// Errors name the field.
	bad := Default()
	bad.Security.APIKeys = []string{"file:" + filepath.Join(dir, "missing")}
	if err := ResolveSecrets(bad); err == nil || !strings.Contains(err.Error(), "security.apiKeys[0]") {
		t.Fatalf("missing file: %v", err)
	}
	bad = Default()
	bad.Security.Tokens.Secret = "file:" + keysFile // two values for a scalar
	if err := ResolveSecrets(bad); err == nil || !strings.Contains(err.Error(), "security.tokens.secret") {
		t.Fatalf("multi-value scalar: %v", err)
	}
	bad = Default()
	bad.Jobs.WebhookSecret = "exec:/nonexistent/command"
	if err := ResolveSecrets(bad); err == nil || !strings.Contains(err.Error(), "jobs.webhookSecret") {
		t.Fatalf("exec failure: %v", err)
	}

	// The _FILE convention for environment variables.
	env := map[string]string{
		"SURFMONKEY_SECURITY_API_KEYS_FILE":                  keysFile,
		"SURFMONKEY_SECURITY_RATE_LIMIT_REDIS_PASSWORD":      "from-env-directly",
		"SURFMONKEY_SECURITY_RATE_LIMIT_REDIS_PASSWORD_FILE": pwFile, // ignored: the plain variable wins
		"SURFMONKEY_SERVER_PORT_FILE":                        write("port", "9999\n"),
	}
	envCfg := Default()
	if err := ApplyEnvFunc(envCfg, func(k string) (string, bool) { v, ok := env[k]; return v, ok }); err != nil {
		t.Fatal(err)
	}
	if len(envCfg.Security.APIKeys) != 2 || envCfg.Security.RateLimit.Redis.Password != "from-env-directly" || envCfg.Server.Port != 9999 {
		t.Fatalf("env file convention: %v %q %d", envCfg.Security.APIKeys, envCfg.Security.RateLimit.Redis.Password, envCfg.Server.Port)
	}
	env = map[string]string{"SURFMONKEY_SECURITY_API_KEYS_FILE": filepath.Join(dir, "nope")}
	if err := ApplyEnvFunc(Default(), func(k string) (string, bool) { v, ok := env[k]; return v, ok }); err == nil || !strings.Contains(err.Error(), "SURFMONKEY_SECURITY_API_KEYS_FILE") {
		t.Fatalf("missing env file: %v", err)
	}
}
