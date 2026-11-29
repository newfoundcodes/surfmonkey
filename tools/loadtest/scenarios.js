// The scenarios of the load test (tools/loadtest/run.sh runs them with k6).
//
// Each one runs on its own, one after the other, so that a number is what one kind of work costs and not the
// sum of what else was going on; the last one mixes them. The browser operations are driven by a fixed number of
// callers that each send the next request when the last one is answered (a closed loop), which is how clients
// of a rendering service behave and what makes the latency at that concurrency the number to read. The health
// check is driven at a fixed rate, since it has no queue to wait in.
//
//   BASE_URL     the server (default http://127.0.0.1:19877)
//   API_KEY      its key (default loadtest-key)
//   SITE         the page host that the server maps to the fixture site (default https://example.com)
//   LOAD_SECONDS the length of each scenario (default 30; the smoke profile uses 5)
//   CONCURRENCY  the callers of each browser operation (default 4)
import http from "k6/http";
import { check, group } from "k6";
import { Trend } from "k6/metrics";

const base = __ENV.BASE_URL || "http://127.0.0.1:19877";
const key = __ENV.API_KEY || "loadtest-key";
const site = __ENV.SITE || "https://example.com";
const seconds = Number(__ENV.LOAD_SECONDS || 30);
const callers = Number(__ENV.CONCURRENCY || 4);
const gap = 3; // seconds between scenarios, so that one does not start while the last is still draining

const headers = { "Content-Type": "application/json", "X-API-Key": key };
const sessionFlow = new Trend("session_flow_ms", true);

// The order in which the scenarios run, and when each starts.
const order = ["warmup", "health", "screenshot", "pdf", "content", "session", "mixed"];
const lengths = { warmup: 10, health: Math.min(seconds, 15) };
const startAt = {};
let t = 0;
for (const name of order) {
  startAt[name] = `${t}s`;
  t += (lengths[name] || seconds) + gap;
}
const closedLoop = (exec, vus, name) => ({ executor: "constant-vus", exec, vus, duration: `${lengths[name] || seconds}s`, startTime: startAt[name] });

export const options = {
  summaryTrendStats: ["avg", "min", "med", "p(90)", "p(95)", "p(99)", "max"],
  scenarios: {
    warmup: closedLoop("warm", 2, "warmup"),
    health: { executor: "constant-arrival-rate", exec: "health", rate: 500, timeUnit: "1s", duration: `${lengths.health}s`, preAllocatedVUs: 50, maxVUs: 200, startTime: startAt.health },
    screenshot: closedLoop("screenshot", callers, "screenshot"),
    pdf: closedLoop("pdf", callers, "pdf"),
    content: closedLoop("content", callers, "content"),
    session: closedLoop("session", callers, "session"),
    mixed: closedLoop("mixed", callers * 2, "mixed"),
  },
  // A threshold also makes k6 export the sub-metric of its scenario, which is how the report gets one row per
  // scenario. The limits are the ones that mean the server is broken, not the ones of a slow machine.
  thresholds: Object.assign(
    {},
    ...["health", "screenshot", "pdf", "content", "session", "mixed"].flatMap((s) => [
      { [`http_req_failed{scenario:${s}}`]: ["rate<0.01"] },
      { [`http_req_duration{scenario:${s}}`]: ["p(95)<20000"] },
      { [`iterations{scenario:${s}}`]: ["count>=0"] },
      { [`checks{scenario:${s}}`]: ["rate>0.99"] },
    ]),
    { session_flow_ms: ["p(95)<30000"] },
  ),
};

function send(op, path, body, type) {
  const res = http.post(`${base}${path}`, JSON.stringify(body), { headers, tags: { op }, responseType: "none", timeout: "60s" });
  check(res, {
    [`${op}: 200`]: (r) => r.status === 200,
    [`${op}: ${type}`]: (r) => String(r.headers["Content-Type"] || "").startsWith(type),
  });
  return res;
}

const doShot = () => send("screenshot", "/api/v1/screenshot", { url: `${site}/article`, format: "jpeg", quality: 70 }, "image/jpeg");
const doPdf = () => send("pdf", "/api/v1/pdf", { url: `${site}/article`, format: "A4" }, "application/pdf");
// The page comes back as JSON, with its HTML in a field.
const doContent = () => send("content", "/api/v1/content", { url: `${site}/products` }, "application/json");

export function warm() {
  doShot();
  doPdf();
  doContent();
}

export function health() {
  const res = http.get(`${base}/health`, { tags: { op: "health" }, responseType: "none" });
  check(res, { "health: 200": (r) => r.status === 200 });
}

export function screenshot() {
  doShot();
}

export function pdf() {
  doPdf();
}

export function content() {
  doContent();
}

// A session of a client that logs in somewhere and works on a page: the requests that such a client sends, one
// after the other. The flow is timed as a whole.
export function session() {
  const started = Date.now();
  group("session flow", () => {
    const json = { headers, tags: { op: "session" }, timeout: "60s" };
    const created = http.post(`${base}/api/v1/sessions`, "{}", json);
    if (!check(created, { "session: created": (r) => r.status === 201 || r.status === 200 })) return;
    const sid = created.json("session.id");
    const opened = http.post(`${base}/api/v1/sessions/${sid}/pages`, JSON.stringify({ url: `${site}/products` }), json);
    if (check(opened, { "session: page opened": (r) => r.status === 201 || r.status === 200 })) {
      const pid = opened.json("page.id");
      const read = http.post(`${base}/api/v1/sessions/${sid}/pages/${pid}/evaluate`, JSON.stringify({ expression: "document.title" }), json);
      check(read, { "session: evaluated": (r) => r.status === 200 });
    }
    http.del(`${base}/api/v1/sessions/${sid}`, null, json);
  });
  sessionFlow.add(Date.now() - started, { scenario: "session" });
}

export function mixed() {
  const dice = Math.random();
  if (dice < 0.6) doShot();
  else if (dice < 0.8) doPdf();
  else doContent();
}
