# Observability assets

Ready-made monitoring for a Surfmonkey deployment:

| File | What it is |
| --- | --- |
| `grafana-dashboard.json` | A Grafana dashboard (Grafana 10 and later) with 45 panels in seven rows over the Prometheus metrics: traffic, latency, the browser pool, sessions and jobs, limits and security, and host resources |
| `prometheus-alerts.yml` | 22 Prometheus alerting rules with severities, summaries and a runbook link each |

Both read the metrics of `GET /metrics`; the [metrics reference](https://newfoundcodes.github.io/surfmonkey/reference/metrics/) lists every series, and a test keeps these files in step with it: every metric a panel or a rule uses must be exposed by the server, and every query must parse.

## Dashboard

In Grafana choose **Dashboards → New → Import**, upload `grafana-dashboard.json` and pick the Prometheus data source. The dashboard has three variables: the data source, `job` and `instance`; `job` and `instance` are filled from `surfmonkey_uptime_seconds`, so they follow however you name the scrape job.

To provision it from files, point a provider at the directory that holds the JSON:

```yaml
# /etc/grafana/provisioning/dashboards/surfmonkey.yml
apiVersion: 1
providers:
  - name: surfmonkey
    folder: Surfmonkey
    type: file
    options:
      path: /var/lib/grafana/dashboards/surfmonkey
```

The data source is a dashboard variable, so the file needs no edits.

## Alert rules

```yaml
# prometheus.yml
rule_files:
  - /etc/prometheus/rules/surfmonkey-alerts.yml
```

```sh
promtool check rules prometheus-alerts.yml
```

The rules assume the scrape job is named `surfmonkey` (`SurfmonkeyDown` and `SurfmonkeyRestartLoop` select on it). Each alert carries a `severity` label (`critical`, `warning` or `info`) for routing in Alertmanager and a `runbook_url` annotation that points at its section of [Alerts and runbooks](https://newfoundcodes.github.io/surfmonkey/operations/alerts/).

The Linux packages install both files under `/usr/share/doc/surfmonkey/observability/`.
