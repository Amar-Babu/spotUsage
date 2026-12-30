package main

import "testing"

func TestCheckDailyBudgetUnconfiguredNeverBlocks(t *testing.T) {
	cfg := defaultConfig() // DailyBudgetUSD == 0
	blocked, spent := checkDailyBudget(cfg)
	if blocked {
		t.Error("expected an unconfigured (0) budget to never block")
	}
	if spent != 0 {
		t.Errorf("expected spent to be reported as 0 when unconfigured, got %v", spent)
	}
}

func TestEvaluateBudgetWarnModeNeverBlocks(t *testing.T) {
	if evaluateBudget(10.0, 5.0, "warn") {
		t.Error("expected warn mode to never block, even over budget")
	}
}

func TestEvaluateBudgetBlockModeBlocksWhenOverBudget(t *testing.T) {
	if !evaluateBudget(10.0, 5.0, "block") {
		t.Error("expected block mode to block once spend reaches the budget")
	}
}

func TestEvaluateBudgetBlockModeBlocksExactlyAtBudget(t *testing.T) {
	if !evaluateBudget(5.0, 5.0, "block") {
		t.Error("expected block mode to block when spend exactly equals the budget")
	}
}

func TestEvaluateBudgetBlockModeAllowsUnderBudget(t *testing.T) {
	if evaluateBudget(1.0, 5.0, "block") {
		t.Error("expected block mode to allow requests while under budget")
	}
}
