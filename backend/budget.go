package main

import (
	"log"
	"time"

	"github.com/amarbabu/spotUsage/backend/db"
)

// dailyBudgetAlertThresholdPercent is when a "approaching budget" warning
// starts logging — matches the 80%-of-threshold "orange" convention the
// frontend's usage indicator already uses (see
// frontend/src/utils/statusColor.ts) for the same "not over yet, but
// worth knowing" signal.
const dailyBudgetAlertThresholdPercent = 80.0

// lastBudgetLogAt throttles the repeated warn-mode log line to once per
// minute — without this, every single proxied request past the alert
// threshold would log, which is noise, not a useful alert.
var lastBudgetLogAt time.Time

// checkDailyBudget reports whether a new request should be blocked for
// exceeding Config.DailyBudgetUSD. cfg.DailyBudgetUSD == 0 means
// unconfigured — always allowed. On any error querying spend, fails open
// (allowed) — the same fail-open philosophy blockStatus() and
// checkGatewayAuth already use: a budget-tracking hiccup must never be why
// a real LLM request gets rejected.
func checkDailyBudget(cfg *Config) (blocked bool, spentUSD float64) {
	if cfg.DailyBudgetUSD <= 0 {
		return false, 0
	}

	since := time.Now().Add(-24 * time.Hour)
	spent, err := db.GetTotalCostSince(since)
	if err != nil {
		log.Printf("budget check: failed to query spend: %v", err)
		return false, 0
	}

	return evaluateBudget(spent, cfg.DailyBudgetUSD, cfg.DailyBudgetEnforcement), spent
}

// evaluateBudget is the pure decision logic checkDailyBudget wraps around
// a live DB query — split out so it's testable without a database (the
// arithmetic/threshold comparison is what actually needs coverage, not
// SQLite round-tripping, which db_test.go already covers separately for
// GetTotalCostSince itself).
func evaluateBudget(spentUSD, budgetUSD float64, enforcement string) bool {
	percent := spentUSD / budgetUSD * 100
	if percent >= dailyBudgetAlertThresholdPercent && time.Since(lastBudgetLogAt) > time.Minute {
		log.Printf("daily spend $%.4f is %.0f%% of the $%.2f budget", spentUSD, percent, budgetUSD)
		lastBudgetLogAt = time.Now()
	}
	return spentUSD >= budgetUSD && enforcement == "block"
}
