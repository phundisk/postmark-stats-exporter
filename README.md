# Postmark stats exporter

Prometheus exporter for [Postmark](https://postmarkapp.com/) outbound statistics per server and message stream.

## License

This project uses the [Apache License 2.0](LICENSE). See [NOTICE](NOTICE) for copyright; you can put your own name there as maintainer.

**Apache 2.0 vs MIT:** Both are very common permissive licenses. **MIT** is short and familiar (preserve the license notice). **Apache 2.0** adds an explicit patent grant and is widely used in larger ecosystems (e.g. many CNCF and Apache Foundation projects). Neither blocks individual maintainers; pick MIT if you want minimal legal text, or keep Apache 2.0 if you prefer alignment with many Prometheus-related exporters and corporate-friendly defaults.

## Docker

The image is a minimal static binary on [distroless](https://github.com/GoogleContainerTools/distroless) (non-root, CA bundle included for HTTPS to Postmark).

**Build locally**

```bash
docker build -t postmark-stats-exporter:latest .
# or: make docker-build
```

**Run**

```bash
docker run --rm -p 8080:8080 \
  -e POSTMARK_ACCOUNT_TOKEN="$POSTMARK_ACCOUNT_TOKEN" \
  postmark-stats-exporter:latest
```

Optional environment variables are the same as in [Configuration](#configuration) (for example `-e SCRAPE_INTERVAL=600`).

**Docker Compose**

```bash
cp .env.example .env
# edit .env — set POSTMARK_ACCOUNT_TOKEN
docker compose up --build
```

**Published images (GitHub Container Registry)**

If you enable GitHub Actions on your fork, pushes to `main` publish `ghcr.io/<owner>/<repo>:latest`. Git tags `v1.2.3` publish semver tags (for example `1.2.3`, `1.2`). Pull requests build the image but do not push.

Replace `<owner>/<repo>` with your GitHub path after publishing, for example:

```bash
docker run --rm -p 8080:8080 \
  -e POSTMARK_ACCOUNT_TOKEN="$POSTMARK_ACCOUNT_TOKEN" \
  ghcr.io/your-org/postmark-stats-exporter:latest
```

**Orchestrator probes**

Use HTTP checks on `/health` (liveness) and `/metrics` (metrics scrape). The container image does not ship a shell, so Docker `HEALTHCHECK` with `curl` is not used; Kubernetes `httpGet` on `/health` is ideal.

## Behaviour

- Refreshes metrics from Postmark on a configurable interval (**default 10 minutes**).
- Authenticates with the **account** API token (`X-Postmark-Account-Token`) to [list servers](https://postmarkapp.com/developer/api/servers-api).
- Applies **include** / **exclude** server ID filters when configured.
- For each server, uses that server’s first `ApiTokens` entry to call the [message streams](https://postmarkapp.com/developer/api/message-streams-api) and [outbound stats overview](https://postmarkapp.com/developer/api/stats-api) APIs.
- Stats queries use `fromdate` / `todate` (calendar days in **`America/New_York`**, matching [Postmark’s documentation](https://postmarkapp.com/developer/api/stats-api): stats are stored in Eastern time). The window is derived from **`scrape_interval`** (see below). Postmark does not let you request aggregates in UTC; the exporter must use their date semantics.
- Per-stream metrics include labels **`query_from`** / **`query_to`** as those same `YYYY-MM-DD` strings (Eastern calendar dates passed to the API). For PromQL and dashboards that think in UTC, use the global gauges **`postmark_stats_query_window_start_timestamp_seconds`** and **`postmark_stats_query_window_end_timestamp_seconds`**: Unix seconds for the half-open interval `[start, end)` (i.e. `end` is exclusive), representing the same Postmark window as absolute instants.
- Exposes labels **`server`**, **`server_id`**, **`message_stream`**, **`message_stream_name`** on stream metrics.
- Serves **`/metrics`** for Prometheus and **`/health`** for liveness.

### Postmark stats granularity

Postmark’s [Stats API](https://postmarkapp.com/developer/api/stats-api) is **day-based only**: `fromdate` / `todate` are dates (`YYYY-MM-DD`), not times. The overview endpoint returns **one aggregate** for that whole range; other stats endpoints break metrics into a **`Days`** list, which is still **one bucket per calendar day** (Eastern), not hourly or by minute.

So there is **no finer official “stats rollup”** in that API. For near–real-time or sub-daily volume you typically use **webhooks** (delivery, bounce, open, click, etc.) and emit your own metrics, or use **message search** / activity APIs in a much heavier, pull-based way—not something this exporter tries to replace.

## Configuration

Environment variables map to the same keys as [Viper](https://github.com/spf13/viper) (e.g. `scrape_interval` → `SCRAPE_INTERVAL`). Flags are also supported (`--help`).

| Variable / flag | Description |
|-----------------|-------------|
| `POSTMARK_ACCOUNT_TOKEN` / `--postmark_account_token` | **Required.** Account token from the Postmark API Tokens tab. |
| `SCRAPE_INTERVAL` / `--scrape_interval` | Seconds between Postmark refresh cycles. Default: **600** (10 minutes). |
| `INCLUDE_SERVERS` / `--include_servers` | Comma-separated **numeric server IDs** to include. If empty, all servers are candidates. |
| `EXCLUDE_SERVERS` / `--exclude_servers` | Comma-separated server IDs to drop after include filtering. |
| `POSTMARK_TIMEOUT` / `--postmark_timeout` | HTTP client timeout for Postmark (e.g. `30s`). Default: **30s**. |
| `LISTEN` / `--listen` | Listen address. Default: `:8080`. |
| `METRICS_PATH` / `--metrics_path` | Metrics path. Default: `/metrics`. |
| `LOG_LEVEL` / `--log_level` | `debug`, `info`, `warn`, `error`. Default: `info`. |

## Metrics

All stream metrics are gauges (values match Postmark’s aggregate for the requested `fromdate`–`todate` range).

**Scraping many times per day:** Prometheus does **not** add successive scrapes together. Each scrape stores a **new sample** at that time; the series is the history of “whatever Postmark returned then.” Grafana shows that over time—usually you plot the value or use the latest point. So you are **not** double-counting by polling more often.

For **today’s** Eastern calendar day, Postmark’s own total for `sent` (etc.) usually **rises during the day** as more mail is counted. That is Postmark updating the underlying day aggregate, not Prometheus stacking scrapes. If `query_from` / `query_to` span multiple days, the value is the combined aggregate for that whole range until the window changes (e.g. after midnight Eastern).

- `postmark_stats_query_window_start_timestamp_seconds` — Unix time of 00:00 `America/New_York` on `query_from` (same instant, standard UTC-based Unix)
- `postmark_stats_query_window_end_timestamp_seconds` — Unix time of 00:00 `America/New_York` on the day **after** `query_to` (exclusive end of the window)
- `postmark_stats_last_scrape_timestamp_seconds`
- `postmark_stats_scrape_errors` — error count for the last refresh cycle
- `postmark_stats_sent`, `postmark_stats_bounced`, `postmark_stats_smtp_api_errors`
- `postmark_stats_bounce_rate_ratio`, `postmark_stats_spam_complaints`, `postmark_stats_spam_complaints_rate_ratio`
- `postmark_stats_opens`, `postmark_stats_unique_opens`, `postmark_stats_clicks`, `postmark_stats_unique_links_clicked`
- `postmark_stats_tracked_links_sent`, `postmark_stats_tracked_messages`
- `postmark_stats_with_link_tracking`, `postmark_stats_with_open_tracking`
- `postmark_stats_with_client_recorded`, `postmark_stats_with_platform_recorded`

## Build and run

```bash
go build -o postmark-stats-exporter .
export POSTMARK_ACCOUNT_TOKEN="your-account-token"
./postmark-stats-exporter
```

Example with filters:

```bash
export POSTMARK_ACCOUNT_TOKEN="..."
export SCRAPE_INTERVAL=600
export INCLUDE_SERVERS="12345,67890"
export EXCLUDE_SERVERS="99999"
./postmark-stats-exporter --log_level=debug
```

## Requirements

- Go **1.23+** (for building from source)
- Account token must be allowed to list servers; each server must expose at least one server API token in the list-servers response (Postmark includes this for account-level listing).

## Contributing

Issues and pull requests are welcome. By contributing, you agree your contributions are licensed under Apache 2.0, consistent with this project.
