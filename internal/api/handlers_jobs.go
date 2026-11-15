package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/jobs"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// JobRequest submits a job.
type JobRequest struct {
	Type           string            `json:"type" doc:"Operation type (any one-shot endpoint name)." example:"screenshot"`
	Request        json.RawMessage   `json:"request" doc:"Request body of that endpoint." example:"{\"url\":\"https://example.com\",\"fullPage\":true}"`
	CallbackURL    string            `json:"callbackUrl,omitempty" doc:"Webhook that receives the job document when it finishes." example:"https://hooks.example.com/surfmonkey"`
	CallbackSecret string            `json:"callbackSecret,omitempty" doc:"Secret used to sign this job's webhook instead of jobs.webhookSecret (Surfmonkey-Signature header)."`
	Metadata       map[string]string `json:"metadata,omitempty" doc:"Client metadata echoed in the job."`
	Priority       int               `json:"priority,omitempty" doc:"Higher priority jobs run first."`
	NotBefore      *time.Time        `json:"notBefore,omitempty" doc:"Do not start before this time (RFC 3339)." example:"2026-11-16T08:00:00+08:00"`
	DelayMs        int64             `json:"delayMs,omitempty" doc:"Shortcut for notBefore relative to now, in milliseconds." example:"60000"`
	Deadline       *time.Time        `json:"deadline,omitempty" doc:"Fail with deadline_exceeded unless finished by this time (RFC 3339); the browser operation is interrupted when it passes."`
	TimeoutMs      int64             `json:"timeoutMs,omitempty" doc:"Shortcut for deadline relative to the start time, in milliseconds (notBefore + timeoutMs when scheduled)."`
}

// JobListResponse lists jobs.
type JobListResponse struct {
	Jobs  []*jobs.Job `json:"jobs" doc:"Jobs, newest first."`
	Count int         `json:"count" doc:"Number of jobs returned."`
	Stats jobs.Stats  `json:"stats" doc:"Queue counters."`
}

// JobTypesResponse lists job types.
type JobTypesResponse struct {
	Types []string `json:"types" doc:"Supported job types."`
}

func (s *Server) registerJobRoutes(r *Router) {
	if s.jobs == nil {
		return
	}
	tag := []string{"Jobs"}
	r.Handle("POST", "/api/v1/jobs", s.handleCreateJob, openapi.Op{ID: "createJob", Idempotent: true, Summary: "Submit a job", Description: "Queues a one-shot operation for asynchronous execution. Poll the job or supply a callbackUrl to be notified. Binary results are fetched from /result.", Tags: tag, Request: JobRequest{}, RequestExample: map[string]any{"type": "pdf", "request": map[string]any{"url": "https://example.com", "format": "A4"}, "callbackUrl": "https://hooks.example.com/surfmonkey"}, Responses: []openapi.Resp{{Status: 202, Description: "Job accepted.", Body: jobs.Job{}}}})
	r.Handle("GET", "/api/v1/jobs", s.handleListJobs, openapi.Op{ID: "listJobs", Summary: "List jobs", Tags: tag, Params: []openapi.Param{{Name: "status", Description: "Filter by status.", Enum: []string{"queued", "running", "succeeded", "failed", "canceled"}}, {Name: "type", Description: "Filter by type."}, {Name: "limit", Type: "integer", Description: "Maximum jobs (default 100)."}}, Responses: []openapi.Resp{{Status: 200, Description: "Jobs.", Body: JobListResponse{}}}})
	r.Handle("GET", "/api/v1/jobs/types", func(c *Ctx) error { return c.OK(JobTypesResponse{Types: s.jobs.Types()}) }, openapi.Op{ID: "listJobTypes", Summary: "List job types", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Types.", Body: JobTypesResponse{}}}})
	r.Handle("GET", "/api/v1/jobs/stats", func(c *Ctx) error { return c.OK(s.jobs.Stats()) }, openapi.Op{ID: "jobStats", Summary: "Job queue statistics", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Counters.", Body: jobs.Stats{}}}})
	r.Handle("GET", "/api/v1/jobs/{jobId}", s.handleGetJob, openapi.Op{ID: "getJob", Summary: "Get a job", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Job.", Body: jobs.Job{}}}})
	r.Handle("GET", "/api/v1/jobs/{jobId}/result", s.handleJobResult, openapi.Op{ID: "getJobResult", Summary: "Download a job result", Description: "Returns the binary result (image, PDF, archive) or the JSON result of a succeeded job. Returns 409 while the job is not finished.", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Result.", Binary: true, BinaryTypes: []string{"image/png", "image/jpeg", "image/webp", "application/pdf", "application/json"}}}})
	r.Handle("DELETE", "/api/v1/jobs/{jobId}", s.handleDeleteJob, openapi.Op{ID: "deleteJob", Summary: "Cancel or delete a job", Description: "Cancels a queued or running job; deletes a finished job and its result.", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Job after the change.", Body: jobs.Job{}}}})
}

func (s *Server) handleCreateJob(c *Ctx) error {
	var req JobRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	if req.Type == "" {
		return BadRequest("type is required")
	}
	if len(req.Request) == 0 || !json.Valid(req.Request) {
		return BadRequest("request must be a JSON object")
	}
	if _, ok := s.batchHandlers()[req.Type]; !ok {
		return BadRequest("unknown job type %q; see GET /api/v1/jobs/types", req.Type)
	}
	opts := jobs.SubmitOptions{Type: req.Type, Request: req.Request, CallbackURL: req.CallbackURL, CallbackSecret: req.CallbackSecret, Metadata: req.Metadata, Priority: req.Priority, NotBefore: req.NotBefore, Deadline: req.Deadline}
	if req.DelayMs < 0 || req.TimeoutMs < 0 {
		return BadRequest("delayMs and timeoutMs must not be negative")
	}
	if req.DelayMs > 0 {
		if req.NotBefore != nil {
			return BadRequest("use either notBefore or delayMs")
		}
		t := time.Now().Add(time.Duration(req.DelayMs) * time.Millisecond)
		opts.NotBefore = &t
	}
	if req.TimeoutMs > 0 {
		if req.Deadline != nil {
			return BadRequest("use either deadline or timeoutMs")
		}
		base := time.Now()
		if opts.NotBefore != nil {
			base = *opts.NotBefore
		}
		t := base.Add(time.Duration(req.TimeoutMs) * time.Millisecond)
		opts.Deadline = &t
	}
	if req.CallbackSecret != "" && req.CallbackURL == "" {
		return BadRequest("callbackSecret requires callbackUrl")
	}
	job, err := s.jobs.Submit(c.R.Context(), opts)
	if err != nil {
		if strings.Contains(err.Error(), "callback url rejected") {
			return Errorf(http.StatusForbidden, "url_denied", "%s", err.Error())
		}
		if errors.Is(err, jobs.ErrQueueFull) {
			return err
		}
		return BadRequest("%s", err.Error())
	}
	c.W.Header().Set("Location", s.PublicURL()+"/api/v1/jobs/"+job.ID)
	s.mOps.Inc("job.submit")
	return c.JSON(http.StatusAccepted, job)
}

func (s *Server) handleListJobs(c *Ctx) error {
	limit, err := c.QueryInt("limit", 100)
	if err != nil {
		return err
	}
	list := s.jobs.List(jobs.Status(c.Query("status")), c.Query("type"), limit)
	return c.OK(JobListResponse{Jobs: list, Count: len(list), Stats: s.jobs.Stats()})
}

func (s *Server) handleGetJob(c *Ctx) error {
	job, err := s.jobs.Get(c.Param("jobId"))
	if err != nil {
		return err
	}
	return c.OK(job)
}

func (s *Server) handleJobResult(c *Ctx) error {
	job, err := s.jobs.Get(c.Param("jobId"))
	if err != nil {
		return err
	}
	if job.Status != jobs.StatusSucceeded {
		if job.Status == jobs.StatusFailed && job.Error != nil {
			return Errorf(http.StatusConflict, "conflict", "job failed: %s", job.Error.Message).WithDetails(job.Error)
		}
		return Errorf(http.StatusConflict, "conflict", "job is %s", job.Status)
	}
	data, ct, ext, err := s.jobs.Result(job.ID)
	if err != nil {
		return err
	}
	c.W.Header().Set("Content-Type", ct)
	if ext != "json" {
		c.W.Header().Set("Content-Disposition", `inline; filename="`+job.ID+`.`+ext+`"`)
	}
	c.W.WriteHeader(http.StatusOK)
	_, err = c.W.Write(data)
	return err
}

func (s *Server) handleDeleteJob(c *Ctx) error {
	id := c.Param("jobId")
	job, err := s.jobs.Get(id)
	if err != nil {
		return err
	}
	switch job.Status {
	case jobs.StatusQueued, jobs.StatusRunning:
		updated, err := s.jobs.Cancel(id)
		if err != nil {
			return err
		}
		return c.OK(updated)
	default:
		if err := s.jobs.Delete(id); err != nil {
			return err
		}
		return c.Deleted("job", id)
	}
}
