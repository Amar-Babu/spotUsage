package main

import "testing"

// TestValidSessionIDRejectsArgumentInjection guards against a real
// finding from automated security review: session_id flows from
// handleRegisterBlockedSession straight into an exec.Command argv in
// backend/session_watcher.go's resumePausedSession. Without this check, a
// value like "--upgrade" or "-r" stored as a "session_id" would be
// interpreted as a claude CLI flag rather than a positional argument —
// argument injection. Every case here mirrors what the finding called out
// explicitly: reject anything starting with '-', accept a real Claude
// Code session ID (a UUID).
func TestValidSessionIDRejectsArgumentInjection(t *testing.T) {
	tests := []struct {
		name      string
		sessionID string
		wantValid bool
	}{
		{"real Claude Code session ID (UUID)", "8b3000fb-f718-4756-b802-2e53baaad486", true},
		{"leading dash rejected (flag injection)", "--upgrade", false},
		{"single dash flag rejected", "-r", false},
		{"dash-prefixed lookalike rejected", "-8b3000fb-f718-4756-b802-2e53baaad486", false},
		{"empty string rejected", "", false},
		{"too short rejected", "abc123", false},
		{"contains space rejected", "abc 123def", false},
		{"contains shell metacharacter rejected", "abc;rm -rf /", false},
		{"contains slash rejected", "abc/../../etc/passwd", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := validSessionID.MatchString(tt.sessionID)
			if got != tt.wantValid {
				t.Errorf("validSessionID.MatchString(%q) = %v, want %v", tt.sessionID, got, tt.wantValid)
			}
		})
	}
}

func TestValidateConfigUpdate(t *testing.T) {
	tests := []struct {
		name    string
		req     configUpdateRequest
		wantErr bool
	}{
		{"all zero (nothing provided) is valid", configUpdateRequest{}, false},
		{"session threshold in range", configUpdateRequest{SessionThresholdPercentage: 80}, false},
		{"session threshold at upper bound", configUpdateRequest{SessionThresholdPercentage: 100}, false},
		{"session threshold over 100 rejected", configUpdateRequest{SessionThresholdPercentage: 150}, true},
		{"session threshold negative rejected", configUpdateRequest{SessionThresholdPercentage: -5}, true},
		{"weekly threshold over 100 rejected", configUpdateRequest{WeeklyThresholdPercentage: 101}, true},
		{"weekly threshold negative rejected", configUpdateRequest{WeeklyThresholdPercentage: -1}, true},
		{"session token limit negative rejected", configUpdateRequest{SessionTokenLimit: -1}, true},
		{"weekly token limit negative rejected", configUpdateRequest{WeeklyTokenLimit: -1}, true},
		{"session token limit positive is valid", configUpdateRequest{SessionTokenLimit: 500_000_000}, false},
		{"refresh interval negative rejected", configUpdateRequest{RefreshIntervalSeconds: -30}, true},
		{"refresh interval positive is valid", configUpdateRequest{RefreshIntervalSeconds: 600}, false},
		{"daily budget negative rejected", configUpdateRequest{DailyBudgetUSD: -1}, true},
		{"daily budget positive is valid", configUpdateRequest{DailyBudgetUSD: 25.0}, false},
		{"daily budget enforcement 'warn' is valid", configUpdateRequest{DailyBudgetEnforcement: "warn"}, false},
		{"daily budget enforcement 'block' is valid", configUpdateRequest{DailyBudgetEnforcement: "block"}, false},
		{"daily budget enforcement invalid value rejected", configUpdateRequest{DailyBudgetEnforcement: "explode"}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateConfigUpdate(tt.req)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateConfigUpdate(%+v) error = %v, wantErr %v", tt.req, err, tt.wantErr)
			}
		})
	}
}
