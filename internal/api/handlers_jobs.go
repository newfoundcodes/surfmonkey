package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/jobs"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
	"github.com/newfoundcodes/surfmonkey/internal/telemetry"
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
	Count int         `json:"count" doc:"Number of jobs in this page."`
	Total int         `json:"total" doc:"Jobs matching the filters."`
	Stats jobs.Stats  `json:"stats" doc:"Queue counters."`
	Page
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
	r.Handle("GET", "/api/v1/jobs", s.handleListJobs, openapi.Op{ID: "listJobs", Summary: "List jobs", Description: "Jobs newest first, with cursor pagination and filters. Follow nextCursor until hasMore is false.", Tags: tag, Params: []openapi.Param{{Name: "status", Description: "Comma separated statuses to include.", Enum: []string{"queued", "running", "succeeded", "failed", "canceled"}}, {Name: "type", Description: "Comma separated job types to include."}, {Name: "q", Description: "Free text matched against id, type, callback URL, metadata and error."}, {Name: "createdAfter", Description: "Only jobs created after this RFC 3339 time."}, {Name: "createdBefore", Description: "Only jobs created before this RFC 3339 time."}, {Name: "limit", Type: "integer", Description: "Page size (default 100, at most 1000)."}, {Name: "cursor", Description: "Cursor from the previous page."}}, Responses: []openapi.Resp{{Status: 200, Description: "Jobs.", Body: JobListResponse{}}}})
	r.Handle("GET", "/api/v1/jobs/types", func(c *Ctx) error { return c.OK(JobTypesResponse{Types: s.jobs.Types()}) }, openapi.Op{ID: "listJobTypes", Summary: "List job types", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Types.", Body: JobTypesResponse{}}}})
	r.Handle("GET", "/api/v1/jobs/stats", func(c *Ctx) error { return c.OK(s.jobs.Stats()) }, openapi.Op{ID: "jobStats", Summary: "Job queue statistics", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Counters.", Body: jobs.Stats{}}}})
	r.Handle("GET", "/api/v1/jobs/{jobId}", s.handleGetJob, openapi.Op{ID: "getJob", Summary: "Get a job", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Job.", Body: jobs.Job{}}}})
	r.Handle("GET", "/api/v1/jobs/{jobId}/result", s.handleJobResult, openapi.Op{ID: "getJobResult", Summary: "Download a job result", Description: "Returns the binary result (image, PDF, archive) or the JSON result of a succeeded job, streamed from the configured result store. Returns 409 while the job is not finished and 410 once the stored result is gone. With redirect=true and the s3 backend the response is a 302 to a pre-signed object URL (also available as resultUrl in the job document).", Tags: tag, Params: []openapi.Param{{Name: "redirect", Type: "boolean", Description: "Redirect to the store's direct download link when one exists."}}, Responses: []openapi.Resp{{Status: 200, Description: "Result.", Binary: true, BinaryTypes: []string{"image/png", "image/jpeg", "image/webp", "application/pdf", "application/json"}}, {Status: 302, Description: "Redirect to a pre-signed download link."}, {Status: 409, Description: "The job has not finished, or it failed and has no result.", Body: Problem{}}, {Status: 410, Description: "The stored result expired or was deleted.", Body: Problem{}}}})
	r.Handle("GET", "/api/v1/jobs/{jobId}/callbacks", s.handleJobCallbacks, openapi.Op{ID: "listJobCallbacks", Summary: "List webhook delivery attempts", Description: "Every delivery attempt of the job's webhook with its time, HTTP status, error and duration. With the sqlite persistence backend the log survives restarts and attempts replayed after a restart are marked.", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Attempts, oldest first.", Body: JobCallbacksResponse{}}}})
	r.Handle("DELETE", "/api/v1/jobs/{jobId}", s.handleDeleteJob, openapi.Op{ID: "deleteJob", Summary: "Cancel or delete a job", Description: "Cancels a queued or running job; deletes a finished job and its result.", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "The job after it was canceled, or the acknowledgement that a finished job was deleted.", OneOf: []any{jobs.Job{}, DeleteResult{}}}}})
}

// JobCallbacksResponse lists webhook delivery attempts.
type JobCallbacksResponse struct {
	JobID       string          `json:"jobId" doc:"Job id."`
	CallbackURL string          `json:"callbackUrl,omitempty" doc:"Webhook URL."`
	Attempts    []*jobs.Attempt `json:"attempts" doc:"Delivery attempts, oldest first."`
	Count       int             `json:"count" doc:"Number of attempts."`
}

func (s *Server) handleJobCallbacks(c *Ctx) error {
	job, err := c.scopedJob(c.Param("jobId"))
	if err != nil {
		return err
	}
	attempts, err := s.jobs.Attempts(c.R.Context(), job.ID)
	if err != nil {
		return err
	}
	if attempts == nil {
		attempts = []*jobs.Attempt{}
	}
	return c.OK(JobCallbacksResponse{JobID: job.ID, CallbackURL: job.CallbackURL, Attempts: attempts, Count: len(attempts)})
}

func (s *Server) handleCreateJob(c *Ctx) error {
	if err := s.refuseIfDraining(c, "jobs"); err != nil {
		return err
	}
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
	if u := jsonStringField(req.Request, "url"); u != "" {
		c.target(u)
	}
	c.target(req.CallbackURL)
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
	opts.Owner = c.owner()
	opts.Traceparent = telemetry.Traceparent(c.R.Context())
	job, err := s.jobs.Submit(c.R.Context(), opts)
	if err != nil {
		if strings.Contains(err.Error(), "callback url rejected") {
			return Errorf(http.StatusForbidden, "url_denied", "%s", err.Error())
		}
		var unavailable *jobs.UnavailableError
		if errors.Is(err, jobs.ErrQueueFull) || errors.As(err, &unavailable) {
			return err
		}
		return BadRequest("%s", err.Error())
	}
	c.W.Header().Set("Location", s.PublicURL()+"/api/v1/jobs/"+job.ID)
	s.mOps.Inc("job.submit")
	return c.JSON(http.StatusAccepted, job)
}

func (s *Server) handleListJobs(c *Ctx) error {
	limit, err := pageLimit(c, defaultPageLimit)
	if err != nil {
		return err
	}
	beforeTime, beforeID, hasCursor, err := timeCursor(c)
	if err != nil {
		return err
	}
	createdAfter, hasAfter, err := queryTime(c, "createdAfter")
	if err != nil {
		return err
	}
	createdBefore, hasBefore, err := queryTime(c, "createdBefore")
	if err != nil {
		return err
	}
	q := c.Query("q")
	statuses := c.Query("status")
	types := c.Query("type")
	var matched []*jobs.Job
	for _, j := range s.jobs.List("", "", 0) {
		if !c.visibleJob(j) {
			continue
		}
		if !inList(statuses, string(j.Status)) || !inList(types, j.Type) {
			continue
		}
		if hasAfter && !j.CreatedAt.After(createdAfter) {
			continue
		}
		if hasBefore && !j.CreatedAt.Before(createdBefore) {
			continue
		}
		if q != "" {
			hay := []string{j.ID, j.Type, j.CallbackURL}
			for k, v := range j.Metadata {
				hay = append(hay, k, v)
			}
			if j.Error != nil {
				hay = append(hay, j.Error.Code, j.Error.Message)
			}
			if !containsFold(q, hay...) {
				continue
			}
		}
		matched = append(matched, j)
	}
	total := len(matched)
	// Newest first: the cursor marks the last job seen, continue with older ones.
	start := 0
	if hasCursor {
		for i, j := range matched {
			if j.CreatedAt.Before(beforeTime) || (j.CreatedAt.Equal(beforeTime) && j.ID < beforeID) {
				start = i
				break
			}
			start = i + 1
		}
	}
	page := matched[start:]
	resp := JobListResponse{Stats: s.jobs.Stats(), Total: total}
	if len(page) > limit {
		page = page[:limit]
		last := page[len(page)-1]
		resp.NextCursor = makeTimeCursor(last.CreatedAt, last.ID)
		resp.HasMore = true
	}
	if page == nil {
		page = []*jobs.Job{}
	}
	resp.Jobs = page
	resp.Count = len(page)
	return c.OK(resp)
}

func (s *Server) handleGetJob(c *Ctx) error {
	job, err := c.scopedJob(c.Param("jobId"))
	if err != nil {
		return err
	}
	return c.OK(job)
}

func (s *Server) handleJobResult(c *Ctx) error {
	job, err := c.scopedJob(c.Param("jobId"))
	if err != nil {
		return err
	}
	if job.Status != jobs.StatusSucceeded {
		if job.Status == jobs.StatusFailed && job.Error != nil {
			return Errorf(http.StatusConflict, "conflict", "job failed: %s", job.Error.Message).WithDetails(job.Error)
		}
		return Errorf(http.StatusConflict, "conflict", "job is %s", job.Status)
	}
	if redirect, _ := c.QueryBool("redirect", false); redirect {
		if u, ok := s.jobs.ResultURL(c.R.Context(), job.ID); ok {
			http.Redirect(c.W, c.R, u, http.StatusFound)
			return nil
		}
	}
	data, ct, ext, err := s.jobs.Result(c.R.Context(), job.ID)
	if err != nil {
		if errors.Is(err, jobs.ErrResultMissing) {
			return Errorf(http.StatusGone, "result_missing", "the job result is no longer available")
		}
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
	job, err := c.scopedJob(id)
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

// scopedJob resolves a job and hides other tenants' jobs.
func (c *Ctx) scopedJob(id string) (*jobs.Job, error) {
	job, err := c.Server.jobs.Get(id)
	if err != nil {
		return nil, err
	}
	if !c.visibleJob(job) {
		return nil, jobs.ErrNotFound
	}
	return job, nil
}
