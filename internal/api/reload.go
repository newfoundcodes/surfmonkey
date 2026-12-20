package api

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// ReloadResponse reports a reload.
type ReloadResponse struct {
	Keys            int             `json:"keys" doc:"Named keys after the reload."`
	Scripts         int             `json:"scripts" doc:"Registered scripts after the reload."`
	Config          string          `json:"config,omitempty" doc:"Configuration file re-read."`
	DryRun          bool            `json:"dryRun,omitempty" doc:"Nothing was applied: the response shows what a reload would do."`
	Applied         []config.Change `json:"applied,omitempty" doc:"Settings that changed and take effect now, without dropping sessions: the URL policy, the limits, the resource guard thresholds, the render cache settings, the log level and request sampling."`
	RestartRequired []config.Change `json:"restartRequired,omitempty" doc:"Settings in the configuration that differ from what the server runs with and need a restart. The server keeps using the running values."`
	Warnings        []string        `json:"warnings,omitempty" doc:"Things that the reload noticed and did not stop for, such as a setting that changed and needs a restart to take effect."`
}

// reloadError is a configuration that could not be loaded or is invalid;
// nothing was changed.
type reloadError struct{ err error }

func (e *reloadError) Error() string {
	return "the configuration was not reloaded and nothing was changed: " + e.err.Error()
}
func (e *reloadError) Unwrap() error { return e.err }

func (s *Server) registerReloadRoute(r *Router) {
	r.Handle("POST", "/api/v1/admin/reload", func(c *Ctx) error {
		dry, err := c.QueryBool("dryRun", false)
		if err != nil {
			return err
		}
		resp, err := s.reload(dry)
		if err != nil {
			var re *reloadError
			if errors.As(err, &re) {
				return BadRequest("%s", re.Error())
			}
			return Errorf(http.StatusInternalServerError, "internal_error", "reload failed: %v", err)
		}
		if !dry {
			s.audit(c, "reload", map[string]any{"keys": resp.Keys, "applied": changePaths(resp.Applied), "restartRequired": changePaths(resp.RestartRequired)})
		}
		return c.OK(resp)
	}, openapi.Op{
		ID:      "adminReload",
		Summary: "Reload the configuration",
		Description: "Re-reads the configuration the way the server read it at start (file, environment variables, command line flags) and applies what can change without a restart and without dropping sessions: named keys and the keys file, registered scripts, the URL policy (security.urlPolicy), the limits (limits.*, except limits.breaker, limits.guards.enabled and limits.guards.interval), the render cache (cache.*), the log level and request sampling (logging.level, logging.sampling). " +
			"A configuration that does not load or validate changes nothing and answers 400. Settings that differ but need a restart are listed in restartRequired and keep their running values. SIGHUP does the same; dryRun=true validates the configuration and shows the changes without applying them.",
		Tags: []string{"Admin"}, Admin: true,
		Params:    []openapi.Param{{Name: "dryRun", In: "query", Type: "boolean", Description: "Validate and report the changes without applying them."}},
		Responses: []openapi.Resp{{Status: 200, Description: "What was applied and what needs a restart.", Body: ReloadResponse{}}, {Status: 400, Description: "The configuration cannot be loaded or is invalid; nothing was changed.", Body: Problem{}}},
	})
}

func changePaths(cs []config.Change) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Path
	}
	return out
}

// Reload re-reads the configuration and applies the settings that do not
// need a restart: named keys and registered scripts, the URL policy, the
// limits and resource guard thresholds, the log level and request
// sampling. A configuration that does not load or validate changes nothing.
func (s *Server) Reload() (ReloadResponse, error) { return s.reload(false) }

// PreviewReload does what Reload does without applying anything.
func (s *Server) PreviewReload() (ReloadResponse, error) { return s.reload(true) }

func (s *Server) reload(dryRun bool) (ReloadResponse, error) {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	resp := ReloadResponse{DryRun: dryRun}
	running := s.live.Load()
	var fresh *config.Config
	switch {
	case s.loader != nil:
		f, err := s.loader()
		if err != nil {
			return resp, &reloadError{err}
		}
		fresh, resp.Config = f, s.configPath
	case s.configPath != "":
		f, _, err := config.Load(s.configPath, false)
		if err != nil {
			return resp, &reloadError{err}
		}
		fresh, resp.Config = f, s.configPath
	}
	next := running
	if fresh != nil {
		if err := fresh.Validate(); err != nil {
			return resp, &reloadError{err}
		}
		changes := config.Diff(running, fresh)
		resp.Applied, resp.RestartRequired = config.SplitChanges(changes)
		// Without a switchable log level the server cannot apply logging.level.
		if s.logLevel == nil {
			keep := resp.Applied[:0:0]
			for _, c := range resp.Applied {
				if c.Path == "logging.level" {
					resp.RestartRequired = append(resp.RestartRequired, c)
					continue
				}
				keep = append(keep, c)
			}
			resp.Applied = keep
			fresh.Logging.Level = running.Logging.Level
		}
		next = config.Merged(running, fresh)
	}
	// Everything that can fail is checked before anything is swapped, so a
	// reload that fails has changed nothing: the configuration validated
	// above, the scripts directory and the keys, with the new settings.
	configured := configuredKeys(next)
	var err error
	if resp.Keys, err = s.keys.Check(configured); err != nil {
		return resp, &reloadError{err}
	}
	if resp.Scripts, err = s.scripts.Check(next.Limits.MaxScriptLength); err != nil {
		return resp, &reloadError{err}
	}
	if dryRun {
		return resp, nil
	}
	s.scripts.SetMaxSize(next.Limits.MaxScriptLength)
	if err := s.scripts.Reload(); err != nil {
		return resp, &reloadError{err}
	}
	resp.Scripts = s.scripts.Count()
	if err := s.keys.Reload(configured); err != nil {
		return resp, &reloadError{err}
	}
	resp.Keys = s.keys.Count()
	if fresh != nil && len(resp.Applied) > 0 {
		s.applyLive(next)
	}
	s.live.Store(next)
	for _, c := range resp.RestartRequired {
		resp.Warnings = append(resp.Warnings, fmt.Sprintf("%s changed in the configuration and needs a restart to take effect", c.Path))
	}
	attrs := []any{"keys", resp.Keys, "scripts", resp.Scripts, "config", resp.Config, "applied", len(resp.Applied), "restartRequired", len(resp.RestartRequired)}
	if len(resp.Applied) > 0 {
		attrs = append(attrs, "settings", strings.Join(changePaths(resp.Applied), ","))
	}
	s.log.Info("reloaded", attrs...)
	for _, w := range resp.Warnings {
		s.log.Warn(w)
	}
	return resp, nil
}

// applyLive switches the running server to the live settings of next. Each
// piece is a single atomic swap, so requests in flight finish with the
// values they started with and new ones see the new values.
func (s *Server) applyLive(next *config.Config) {
	changedPolicy := !reflect.DeepEqual(s.policy.Config(), next.Security.URLPolicy)
	if changedPolicy {
		s.policy.Update(next.Security.URLPolicy)
		// A connection that was judged under the old rules is not trusted under the new ones.
		s.engine.Outbound().Reset()
	}
	changedLimits := rendersDiffer(s.effectiveConfig().Limits, next.Limits)
	s.engine.SetLimits(next.Limits)
	s.rcache.apply(next.Cache)
	if changedPolicy || changedLimits {
		// An answer that was kept was made under rules that no longer hold: what may be opened, and how large
		// or long a request may be.
		s.rcache.purge("", "")
	}
	sampling := next.Logging.Sampling
	s.sampling.Store(&sampling)
	if s.logLevel != nil {
		s.logLevel.Set(next.Logging.SlogLevel())
	}
	if s.guard != nil {
		s.guard.Reconfigure(s.guardOptions(next))
		s.guard.Sample()
	}
}

// effectiveConfig is the configuration the server runs with now: what it
// started with plus whatever a reload applied.
func (s *Server) effectiveConfig() *config.Config { return s.live.Load() }

// rendersDiffer reports whether two sets of limits can make the same request give different answers. The thresholds
// of the resource guards say when the server refuses work, which an answer does not depend on, and the circuit
// breaker needs a restart.
func rendersDiffer(a, b config.LimitsConfig) bool {
	a.Guards, b.Guards = config.GuardsConfig{}, config.GuardsConfig{}
	a.Breaker, b.Breaker = config.BreakerConfig{}, config.BreakerConfig{}
	return !reflect.DeepEqual(a, b)
}
