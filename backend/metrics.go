package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/amarbabu/spotUsage/backend/db"
)

// metricsWindow is how far back /metrics aggregates request_log and
// provider_usage rows — 24h gives a rolling day view, refreshed on every
// scrape rather than cached, matching Prometheus's own pull model (the
// scraper controls freshness via its own interval, not us).
const metricsWindow = 24 * time.Hour

// renderMetrics produces a Prometheus text-exposition-format snapshot
// (https://prometheus.io/docs/instrumenting/exposition_formats/). Kept as
// a plain string builder rather than pulling in the official client
// library — this is a small, fixed set of gauges/counters computed
// directly from data already in SQLite, not something that needs the
// registry/collector machinery a long-lived in-process metrics library is
// built for.
func renderMetrics(gm *GatewayManager) (string, error) {
	var b strings.Builder
	since := time.Now().Add(-metricsWindow)

	// Request counts + latency, by provider and outcome.
	counts, err := db.GetRequestOutcomeCounts(since)
	if err != nil {
		return "", fmt.Errorf("request outcome counts: %w", err)
	}
	writeHelp(&b, "spotusage_requests_total", "counter", "Gateway requests in the last 24h, by provider and outcome")
	writeHelp(&b, "spotusage_request_latency_ms_avg", "gauge", "Average request latency in ms in the last 24h, by provider and outcome")
	writeHelp(&b, "spotusage_cache_hits_total", "counter", "Cache hits in the last 24h, by provider")
	sort.Slice(counts, func(i, j int) bool {
		if counts[i].ProviderID != counts[j].ProviderID {
			return counts[i].ProviderID < counts[j].ProviderID
		}
		return counts[i].Outcome < counts[j].Outcome
	})
	var totalCacheHits int
	for _, c := range counts {
		provider := labelValue(c.ProviderID)
		outcome := labelValue(c.Outcome)
		fmt.Fprintf(&b, "spotusage_requests_total{provider=%q,outcome=%q} %d\n", provider, outcome, c.Count)
		fmt.Fprintf(&b, "spotusage_request_latency_ms_avg{provider=%q,outcome=%q} %.2f\n", provider, outcome, c.AvgLatencyMs)
		totalCacheHits += c.CacheHitCount
	}
	fmt.Fprintf(&b, "spotusage_cache_hits_total %d\n", totalCacheHits)

	// Cost/token usage per provider+model.
	usage, err := db.GetProviderUsageSummary(since)
	if err != nil {
		return "", fmt.Errorf("provider usage summary: %w", err)
	}
	writeHelp(&b, "spotusage_provider_input_tokens_total", "counter", "Input tokens recorded in the last 24h, by provider and model")
	writeHelp(&b, "spotusage_provider_output_tokens_total", "counter", "Output tokens recorded in the last 24h, by provider and model")
	writeHelp(&b, "spotusage_provider_cost_usd_total", "counter", "Estimated cost in USD in the last 24h, by provider and model")
	sort.Slice(usage, func(i, j int) bool {
		if usage[i].ProviderID != usage[j].ProviderID {
			return usage[i].ProviderID < usage[j].ProviderID
		}
		return usage[i].Model < usage[j].Model
	})
	for _, u := range usage {
		provider := labelValue(u.ProviderID)
		model := labelValue(u.Model)
		fmt.Fprintf(&b, "spotusage_provider_input_tokens_total{provider=%q,model=%q} %d\n", provider, model, u.InputTokens)
		fmt.Fprintf(&b, "spotusage_provider_output_tokens_total{provider=%q,model=%q} %d\n", provider, model, u.OutputTokens)
		fmt.Fprintf(&b, "spotusage_provider_cost_usd_total{provider=%q,model=%q} %.6f\n", provider, model, u.CostUSD)
	}

	// Circuit breaker state per provider (0=closed, 1=half-open, 2=open —
	// numeric so it graphs cleanly; label carries the human-readable name
	// too for anyone just reading raw scrape output).
	writeHelp(&b, "spotusage_circuit_breaker_state", "gauge", "0=closed, 1=half-open, 2=open, by provider")
	breakers := globalBreakers.snapshot()
	ids := make([]string, 0, len(breakers))
	for id := range breakers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		fmt.Fprintf(&b, "spotusage_circuit_breaker_state{provider=%q,state=%q} %d\n",
			labelValue(id), circuitStateName(breakers[id]), int(breakers[id]))
	}

	// Live usage gauges — same numbers GetStatus() already computes, just
	// exposed in scrape-friendly form.
	status := gm.GetStatus()
	writeHelp(&b, "spotusage_session_usage_percent", "gauge", "Current 5h session usage percent (-1 if unknown)")
	writeHelp(&b, "spotusage_weekly_usage_percent", "gauge", "Current 7d weekly usage percent (-1 if unknown)")
	writeHelp(&b, "spotusage_gateway_blocked", "gauge", "1 if the gateway is currently blocking requests, else 0")
	fmt.Fprintf(&b, "spotusage_session_usage_percent %.4f\n", status.SessionUsagePercent)
	fmt.Fprintf(&b, "spotusage_weekly_usage_percent %.4f\n", status.WeeklyUsagePercent)
	fmt.Fprintf(&b, "spotusage_gateway_blocked %d\n", boolToInt(status.IsBlocked))

	return b.String(), nil
}

func writeHelp(b *strings.Builder, name, metricType, help string) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, metricType)
}

func circuitStateName(s circuitState) string {
	switch s {
	case circuitOpen:
		return "open"
	case circuitHalfOpen:
		return "half_open"
	default:
		return "closed"
	}
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// labelValue escapes a string for safe use inside a Prometheus label
// value (quotes and backslashes are the only characters that need it in
// the text exposition format), and substitutes a placeholder for empty
// values so every metric line has a non-empty provider/model label even
// for outcomes recorded before routing resolved (e.g. "blocked").
func labelValue(s string) string {
	if s == "" {
		s = "unknown"
	}
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}
