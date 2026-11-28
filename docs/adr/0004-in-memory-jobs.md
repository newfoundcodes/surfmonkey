# 0004. Run jobs in the server, with SQLite behind them and Redis only for clusters

- **Status:** Accepted
- **Date:** 2026-11-28
- **Topic:** In-memory jobs
- **Summary:** The job queue lives in the memory of the server process and is written through to an embedded SQLite database; a Redis queue is an option for several nodes, and nothing needs either to run jobs.

## Context

Long renders, big PDFs and bulk work do not fit a synchronous HTTP request. A client wants to submit the work, get an answer at once, and come back later to poll for the result or receive a webhook.

The usual home for such a queue is a service of its own: Redis, a message broker, a database. Surfmonkey is a server that is meant to be one file that starts: a process with an embedded browser and no required neighbours. A queue that needed a second service to run would give that up for everyone, to serve the people who run many nodes.

What the queue has to hold is bounded: the jobs that wait, the jobs that run, and the finished jobs and their results for as long as a client needs them to poll.

## Decision

The queue is a part of the server process, [`internal/jobs`](../../internal/jobs/).

- **In memory.** Waiting, running and retained jobs are in the memory of the process. Everything that grows is bounded by configuration: `jobs.queueSize` waiting jobs (a full queue answers `429 limit_exceeded`), `jobs.workers` running at once, `jobs.retention` for a finished job and `jobs.maxResultBytes` for a result. A worker takes a browser slot like a synchronous request does, so jobs and requests share `security.maxConcurrentRequests`. Binary results are in memory too, until `jobs.results.backend` says `dir` or `s3`.
- **Written through to SQLite.** Every change of state of a job, its place in the queue and every webhook attempt are written to an embedded SQLite database (the default, `jobs.persistence.backend: sqlite`, at `<dataDir>/jobs.db`) and read once at start to rebuild the memory. After a restart the waiting and scheduled jobs are back in their order, the jobs that were running are queued again (at most twice, then they fail with `interrupted`) and the webhooks that were due are delivered. The driver is written in Go, so the binary stays free of cgo.
- **Shared through Redis, if asked.** `jobs.queue.backend: redis` makes the nodes that point at one Redis share a queue: Redis Streams with a consumer group, a lease that a running job's node renews and another node takes over when it stops, and scheduled jobs in a sorted set. This is the only mode that needs a service next to Surfmonkey, and it needs a result store that all nodes can reach (`dir` on a shared mount, or `s3`).

Without the Redis queue a job belongs to the node that accepted it. The job names that node (`node`, and the `Surfmonkey-Node` header), and `surfmonkey proxy` routes by it.

## Alternatives

- **An external queue for everyone.** The right shape for a cluster, and it is there as an option. As the only way it would turn the one-file server into a server plus a broker, for a use that a single process serves well.
- **A database as the queue, with no memory in front of it.** One source of truth, but every claim, heartbeat and state change of a job becomes a transaction, and the single-process case pays for what the cluster case needs. Here the database is what the memory is rebuilt from at start, and the queue works from memory in between.
- **Memory only.** Simple, and still there as `jobs.persistence.backend: memory`, but then a restart, a deploy or a crash forgets every job that a client was told to wait for.
- **No jobs: the client brings its own queue.** Clients that have one can still use the synchronous API. Webhooks with signatures and retries, scheduling, priorities and `Idempotency-Key` are what a caller would otherwise write for itself, once for each caller.

## Consequences

- Jobs work on a laptop, in a container and on a host with nothing else installed. The extra services that a cluster needs are the ones that a cluster has.
- Memory is a budget. It is roughly the sum of the retained results, so `retention`, `maxResultBytes` and the size of the queue are the knobs, and a result that has to outlive the process goes to `dir` or `s3`.
- A restart is survived by the records and not by memory results. A job that succeeded with a binary result that was in memory comes back marked `resultExpired`, and its `/result` answers `410 result_missing`.
- A write to SQLite that fails does not stop the queue: it is logged and counted (`persistErrors` in `GET /api/v1/jobs/stats`) and the job goes on. When the default location is not writable and no path is configured, the server warns and runs with memory persistence instead of refusing to start; a path that was configured and cannot be opened is an error.
- With the Redis queue delivery is at least once. A node that stalls for longer than the lease and then resumes may run a job that another node has taken over, so side effects (a webhook receiver, a write downstream) have to be idempotent. Submitting with an `Idempotency-Key` protects the other side of the same problem, a client that retries a `POST`.
- Persistence and results sit behind two small interfaces (`Store` and `ResultStore`). SQLite, the directory and S3 are implementations of them, and another backend is one more.
- A job is a request that is run later: it runs the handler of a one-shot endpoint, the same table that batches use. `type` names the handler and `request` is its body, so the queue knows nothing about screenshots or PDFs.

## Links

- [Asynchronous jobs](../src/content/docs/guides/jobs.md) and the [jobs configuration](../src/content/docs/configuration/jobs.md#persistence), with the [shared queue across nodes](../src/content/docs/configuration/jobs.md#shared-queue-across-nodes).
- [Scaling](../src/content/docs/deployment/scaling.md): how clients and the proxy find the node of a job.
- [`internal/jobs/persist.go`](../../internal/jobs/persist.go) and [`internal/jobs/cluster.go`](../../internal/jobs/cluster.go)
