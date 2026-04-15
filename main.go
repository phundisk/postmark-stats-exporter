package main

import (
	"context"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nelkinda/health-go"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"postmark-stats-exporter/postmark"
)

var log = logrus.New()

// query_from / query_to are YYYY-MM-DD calendar dates in America/New_York, matching Postmark’s stats API.
var streamLabelNames = []string{
	"server", "server_id", "message_stream", "message_stream_name", "query_from", "query_to",
}

func main() {
	cmd := &cobra.Command{
		Use:   "postmark-stats-exporter",
		Short: "Prometheus exporter for Postmark server and message stream statistics",
		Run:   run,
	}

	viper.AutomaticEnv()
	flags := cmd.Flags()

	flags.String("listen", ":8080", "listen address (addr:port)")
	flags.String("metrics_path", "/metrics", "HTTP path for Prometheus metrics")
	flags.String("postmark_account_token", "", "Postmark account API token (required)")
	flags.Duration("postmark_timeout", 30*time.Second, "HTTP timeout for Postmark API calls")
	flags.String("include_servers", "", "comma-separated server IDs to include only (empty = all)")
	flags.String("exclude_servers", "", "comma-separated server IDs to exclude")
	flags.Int("scrape_interval", 600, "seconds between Postmark API refresh cycles")
	flags.String("log_level", "info", "log level: debug, info, warn, error")

	_ = viper.BindPFlags(flags)
	for _, key := range []string{
		"listen", "metrics_path", "postmark_account_token", "postmark_timeout",
		"include_servers", "exclude_servers", "scrape_interval", "log_level",
	} {
		_ = viper.BindEnv(key)
	}
	viper.SetDefault("listen", ":8080")
	viper.SetDefault("metrics_path", "/metrics")
	viper.SetDefault("postmark_timeout", 30*time.Second)
	viper.SetDefault("scrape_interval", 600)
	viper.SetDefault("log_level", "info")

	if err := cmd.Execute(); err != nil {
		log.Fatal(err)
	}
}

func run(_ *cobra.Command, _ []string) {
	setLogLevel(viper.GetString("log_level"))

	token := viper.GetString("postmark_account_token")
	if strings.TrimSpace(token) == "" {
		log.Fatal("postmark_account_token is required (env POSTMARK_ACCOUNT_TOKEN)")
	}

	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		log.Fatalf("timezone: %v", err)
	}

	client := postmark.NewClient(viper.GetDuration("postmark_timeout"))
	reg := prometheus.NewRegistry()
	collector := newStatsCollector(client, token, loc)
	reg.MustRegister(collector)

	scrapeInterval := time.Duration(viper.GetInt("scrape_interval")) * time.Second
	if scrapeInterval <= 0 {
		log.Fatal("scrape_interval must be positive")
	}
	log.Infof("Postmark refresh interval: %s", scrapeInterval)

	collector.scrape(context.Background())
	log.Info("Initial Postmark scrape completed")

	go func() {
		t := time.NewTicker(scrapeInterval)
		defer t.Stop()
		for range t.C {
			collector.scrape(context.Background())
		}
	}()

	metricsPath := viper.GetString("metrics_path")
	if !strings.HasPrefix(metricsPath, "/") {
		metricsPath = "/" + metricsPath
	}

	http.Handle(metricsPath, promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
	h := health.New(health.Health{})
	http.HandleFunc("/health", h.Handler)

	addr := viper.GetString("listen")
	log.Infof("Serving metrics on %s%s", addr, metricsPath)
	srv := &http.Server{
		Addr:              addr,
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}

func setLogLevel(s string) {
	switch strings.ToLower(s) {
	case "debug":
		log.SetLevel(logrus.DebugLevel)
		log.SetReportCaller(true)
	case "warn", "warning":
		log.SetLevel(logrus.WarnLevel)
	case "error":
		log.SetLevel(logrus.ErrorLevel)
	default:
		log.SetLevel(logrus.InfoLevel)
	}
	log.SetFormatter(&logrus.TextFormatter{
		TimestampFormat: "2006-01-02 15:04:05",
		FullTimestamp:   true,
		CallerPrettyfier: func(f *runtime.Frame) (string, string) {
			parts := strings.Split(f.File, "/")
			file := parts[len(parts)-1]
			return "file:" + file, "func:" + f.Function
		},
	})
}

func parseIDSet(s string) map[int64]struct{} {
	out := make(map[int64]struct{})
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			log.Warnf("skip invalid server id %q", part)
			continue
		}
		out[id] = struct{}{}
	}
	return out
}

func filterServers(servers []postmark.Server, include, exclude map[int64]struct{}) []postmark.Server {
	var out []postmark.Server
	for _, s := range servers {
		if len(include) > 0 {
			if _, ok := include[s.ID]; !ok {
				continue
			}
		}
		if _, ok := exclude[s.ID]; ok {
			log.Debugf("excluding server %d %q", s.ID, s.Name)
			continue
		}
		out = append(out, s)
	}
	return out
}

// statsDateRange returns Postmark API fromdate/todate (inclusive calendar days in loc, typically America/New_York)
// and the same window as UTC-based Unix instants: [windowStart, windowEndExclusive).
func statsDateRange(loc *time.Location, scrapeInterval int) (from, to string, windowStart, windowEndExclusive time.Time) {
	return statsDateRangeAt(time.Now(), loc, scrapeInterval)
}

func statsDateRangeAt(now time.Time, loc *time.Location, scrapeInterval int) (from, to string, windowStart, windowEndExclusive time.Time) {
	interval := time.Duration(scrapeInterval) * time.Second
	end := now.In(loc)
	start := end.Add(-interval)
	firstDay := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, loc)
	lastDay := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, loc)
	from = firstDay.Format("2006-01-02")
	to = lastDay.Format("2006-01-02")
	windowStart = firstDay
	windowEndExclusive = lastDay.AddDate(0, 0, 1)
	return from, to, windowStart, windowEndExclusive
}

type statsCollector struct {
	mu             sync.Mutex
	client         *postmark.Client
	accountToken   string
	loc            *time.Location
	lastScrapeUnix float64
	scrapeErrors   float64

	queryWindowStartUnix          float64
	queryWindowEndExclusiveUnix   float64

	descScrapeTimestamp *prometheus.Desc
	descScrapeErrors    *prometheus.Desc
	descQueryWindowStart *prometheus.Desc
	descQueryWindowEnd   *prometheus.Desc

	descSent                 *prometheus.Desc
	descBounced              *prometheus.Desc
	descSMTPAPIErrors        *prometheus.Desc
	descBounceRate           *prometheus.Desc
	descSpamComplaints       *prometheus.Desc
	descSpamComplaintsRate   *prometheus.Desc
	descOpens                *prometheus.Desc
	descUniqueOpens          *prometheus.Desc
	descTotalClicks          *prometheus.Desc
	descUniqueLinksClicked   *prometheus.Desc
	descTotalTrackedLinksSent *prometheus.Desc
	descTracked              *prometheus.Desc
	descWithLinkTracking     *prometheus.Desc
	descWithOpenTracking     *prometheus.Desc
	descWithClientRecorded   *prometheus.Desc
	descWithPlatformRecorded *prometheus.Desc

	snapshots []metricSnapshot
}

type metricSnapshot struct {
	desc   *prometheus.Desc
	values []string
	value  float64
}

func newStatsCollector(client *postmark.Client, accountToken string, loc *time.Location) *statsCollector {
	const ns = "postmark"
	sub := "stats"
	l := streamLabelNames
	return &statsCollector{
		client:       client,
		accountToken: accountToken,
		loc:          loc,
		descScrapeTimestamp: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "last_scrape_timestamp_seconds"),
			"Unix time of the last completed Postmark refresh cycle",
			nil, nil,
		),
		descScrapeErrors: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "scrape_errors"),
			"Number of errors during the last refresh (per-stream or server fetches)",
			nil, nil,
		),
		descQueryWindowStart: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "query_window_start_timestamp_seconds"),
			"Start of the Postmark stats window as Unix seconds (instant of 00:00 America/New_York on query_from; same instant expressed in UTC)",
			nil, nil,
		),
		descQueryWindowEnd: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "query_window_end_timestamp_seconds"),
			"Exclusive end of the Postmark stats window as Unix seconds (00:00 America/New_York on the day after query_to)",
			nil, nil,
		),
		descSent: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "sent"),
			"Emails sent for Postmark fromdate–todate (labels query_from/query_to are YYYY-MM-DD in America/New_York, matching the API)",
			l, nil,
		),
		descBounced: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "bounced"),
			"Bounced emails in the queried date range",
			l, nil,
		),
		descSMTPAPIErrors: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "smtp_api_errors"),
			"SMTP API errors in the queried date range",
			l, nil,
		),
		descBounceRate: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "bounce_rate_ratio"),
			"Bounce rate (Postmark field BounceRate, 0–100 scale)",
			l, nil,
		),
		descSpamComplaints: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "spam_complaints"),
			"Spam complaints in the queried date range",
			l, nil,
		),
		descSpamComplaintsRate: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "spam_complaints_rate_ratio"),
			"Spam complaints rate (Postmark field SpamComplaintsRate)",
			l, nil,
		),
		descOpens: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "opens"),
			"Opens in the queried date range",
			l, nil,
		),
		descUniqueOpens: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "unique_opens"),
			"Unique opens in the queried date range",
			l, nil,
		),
		descTotalClicks: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "clicks"),
			"Total clicks on tracked links",
			l, nil,
		),
		descUniqueLinksClicked: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "unique_links_clicked"),
			"Unique links clicked",
			l, nil,
		),
		descTotalTrackedLinksSent: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "tracked_links_sent"),
			"Tracked links sent",
			l, nil,
		),
		descTracked: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "tracked_messages"),
			"Messages sent with link or open tracking",
			l, nil,
		),
		descWithLinkTracking: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "with_link_tracking"),
			"Messages with link tracking enabled",
			l, nil,
		),
		descWithOpenTracking: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "with_open_tracking"),
			"Messages with open tracking enabled",
			l, nil,
		),
		descWithClientRecorded: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "with_client_recorded"),
			"Messages where email client was recorded",
			l, nil,
		),
		descWithPlatformRecorded: prometheus.NewDesc(
			prometheus.BuildFQName(ns, sub, "with_platform_recorded"),
			"Messages where platform was recorded",
			l, nil,
		),
	}
}

func streamLabelValues(serverName string, serverID int64, stream postmark.MessageStream, from, to string) []string {
	return []string{
		serverName,
		strconv.FormatInt(serverID, 10),
		stream.ID,
		stream.Name,
		from,
		to,
	}
}

func (c *statsCollector) scrape(ctx context.Context) {
	from, to, winStart, winEndExcl := statsDateRange(c.loc, viper.GetInt("scrape_interval"))
	winStartUnix := float64(winStart.Unix())
	winEndExclUnix := float64(winEndExcl.Unix())

	include := parseIDSet(viper.GetString("include_servers"))
	exclude := parseIDSet(viper.GetString("exclude_servers"))

	servers, err := c.client.ListServers(ctx, c.accountToken)
	if err != nil {
		log.Errorf("list servers: %v", err)
		c.mu.Lock()
		c.snapshots = nil
		c.scrapeErrors = 1
		c.queryWindowStartUnix = winStartUnix
		c.queryWindowEndExclusiveUnix = winEndExclUnix
		c.lastScrapeUnix = float64(time.Now().Unix())
		c.mu.Unlock()
		return
	}
	servers = filterServers(servers, include, exclude)

	var snaps []metricSnapshot
	var errs int

	for _, srv := range servers {
		token, err := postmark.ServerToken(srv)
		if err != nil {
			log.Warnf("%v", err)
			errs++
			continue
		}
		streams, err := c.client.ListMessageStreams(ctx, token)
		if err != nil {
			log.Errorf("server %d list message streams: %v", srv.ID, err)
			errs++
			continue
		}
		for _, st := range streams {
			if st.ArchivedAt != nil && *st.ArchivedAt != "" {
				continue
			}
			overview, err := c.client.GetOutboundStats(ctx, token, st.ID, from, to)
			if err != nil {
				log.Errorf("server %d stream %s stats: %v", srv.ID, st.ID, err)
				errs++
				continue
			}
			lv := streamLabelValues(srv.Name, srv.ID, st, from, to)
			snaps = append(snaps, overviewToSnapshots(c, overview, lv)...)
		}
	}

	c.mu.Lock()
	c.snapshots = snaps
	c.scrapeErrors = float64(errs)
	c.queryWindowStartUnix = winStartUnix
	c.queryWindowEndExclusiveUnix = winEndExclUnix
	c.lastScrapeUnix = float64(time.Now().Unix())
	c.mu.Unlock()
	log.Debugf("scrape done: %d metric rows, %d errors, from=%s to=%s", len(snaps), errs, from, to)
}

func overviewToSnapshots(c *statsCollector, o *postmark.OutboundOverview, lv []string) []metricSnapshot {
	add := func(desc *prometheus.Desc, v float64) metricSnapshot {
		return metricSnapshot{desc: desc, values: lv, value: v}
	}
	return []metricSnapshot{
		add(c.descSent, float64(o.Sent)),
		add(c.descBounced, float64(o.Bounced)),
		add(c.descSMTPAPIErrors, float64(o.SMTPApiErrors)),
		add(c.descBounceRate, o.BounceRate),
		add(c.descSpamComplaints, float64(o.SpamComplaints)),
		add(c.descSpamComplaintsRate, o.SpamComplaintsRate),
		add(c.descOpens, float64(o.Opens)),
		add(c.descUniqueOpens, float64(o.UniqueOpens)),
		add(c.descTotalClicks, float64(o.TotalClicks)),
		add(c.descUniqueLinksClicked, float64(o.UniqueLinksClicked)),
		add(c.descTotalTrackedLinksSent, float64(o.TotalTrackedLinksSent)),
		add(c.descTracked, float64(o.Tracked)),
		add(c.descWithLinkTracking, float64(o.WithLinkTracking)),
		add(c.descWithOpenTracking, float64(o.WithOpenTracking)),
		add(c.descWithClientRecorded, float64(o.WithClientRecorded)),
		add(c.descWithPlatformRecorded, float64(o.WithPlatformRecorded)),
	}
}

func (c *statsCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.descScrapeTimestamp
	ch <- c.descScrapeErrors
	ch <- c.descQueryWindowStart
	ch <- c.descQueryWindowEnd
	ch <- c.descSent
	ch <- c.descBounced
	ch <- c.descSMTPAPIErrors
	ch <- c.descBounceRate
	ch <- c.descSpamComplaints
	ch <- c.descSpamComplaintsRate
	ch <- c.descOpens
	ch <- c.descUniqueOpens
	ch <- c.descTotalClicks
	ch <- c.descUniqueLinksClicked
	ch <- c.descTotalTrackedLinksSent
	ch <- c.descTracked
	ch <- c.descWithLinkTracking
	ch <- c.descWithOpenTracking
	ch <- c.descWithClientRecorded
	ch <- c.descWithPlatformRecorded
}

func (c *statsCollector) Collect(ch chan<- prometheus.Metric) {
	c.mu.Lock()
	defer c.mu.Unlock()

	ch <- prometheus.MustNewConstMetric(c.descScrapeTimestamp, prometheus.GaugeValue, c.lastScrapeUnix)
	ch <- prometheus.MustNewConstMetric(c.descScrapeErrors, prometheus.GaugeValue, c.scrapeErrors)
	ch <- prometheus.MustNewConstMetric(c.descQueryWindowStart, prometheus.GaugeValue, c.queryWindowStartUnix)
	ch <- prometheus.MustNewConstMetric(c.descQueryWindowEnd, prometheus.GaugeValue, c.queryWindowEndExclusiveUnix)

	for _, snap := range c.snapshots {
		ch <- prometheus.MustNewConstMetric(snap.desc, prometheus.GaugeValue, snap.value, snap.values...)
	}
}
