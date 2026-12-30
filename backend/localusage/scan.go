// Package localusage computes real Claude usage by reading Claude Code's own
// local session transcripts (~/.claude/projects/**/*.jsonl), instead of
// simulating it. Anthropic does not publish a subscription usage API — the
// JSONL transcripts Claude Code already writes locally are the only
// authoritative record available to a third-party tool. This is the same
// approach community tools (ccusage) use; like them,
// the resulting percentage is a local approximation and may not exactly
// match the number Anthropic's servers report via `/usage` in Claude Code.
package localusage

import (
	"bufio"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"
)

const (
	// SessionWindow mirrors Claude Code's 5-hour rolling session limit window.
	SessionWindow = 5 * time.Hour
	// WeeklyWindow mirrors Claude Code's 7-day rolling weekly limit window.
	WeeklyWindow = 7 * 24 * time.Hour
)

// WindowUsage summarizes token usage within a rolling time window anchored
// at the moment the scan ran.
type WindowUsage struct {
	TotalTokens  int64     `json:"total_tokens"`
	MessageCount int       `json:"message_count"`
	WindowStart  time.Time `json:"window_start"`
	LastActivity time.Time `json:"last_activity"`

	// Entries holds one (timestamp, tokens) pair per message counted into
	// this window, sorted ascending by timestamp after Scan() returns.
	// It's what EstimateResumeTime (estimate.go) walks to figure out when
	// old messages will age out of the window enough to drop back under a
	// threshold. Not serialized — it's an internal-use working set, not
	// something worth putting on the wire to the CLI.
	Entries []Entry `json:"-"`
}

// Entry is one message's token contribution to a window, at the time it happened.
type Entry struct {
	Timestamp time.Time
	Tokens    int64
}

type usageFields struct {
	InputTokens              int64 `json:"input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
}

// cacheReadWeight discounts cache_read_input_tokens to match Anthropic's own
// cache-read pricing (~10% of a fresh input token). Without this, summing
// raw usage fields across every message in a window wildly over-counts: each
// turn re-reads almost the entire prior conversation from cache, so
// cache_read_input_tokens dominates every message's usage line (confirmed
// live: 96% of all summed tokens across this machine's transcripts were
// cache reads) and compounds turn over turn in a long session. That's what
// produced session/weekly percentages of 182%/58% against a live/authoritative
// 6%/28% from Claude Code's own accounting.
const cacheReadWeight = 0.1

func (u usageFields) sum() int64 {
	return u.InputTokens + u.CacheCreationInputTokens +
		int64(float64(u.CacheReadInputTokens)*cacheReadWeight) + u.OutputTokens
}

type transcriptLine struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Message   struct {
		Usage usageFields `json:"usage"`
	} `json:"message"`
}

// Scan walks ~/.claude/projects/**/*.jsonl and aggregates assistant-message
// token usage into rolling session (5h) and weekly (7d) windows anchored at
// now. Unreadable files/lines are skipped rather than failing the whole scan
// — a single corrupt or in-progress transcript shouldn't take down usage
// tracking.
func Scan(now time.Time) (session, weekly WindowUsage, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return session, weekly, err
	}

	session.WindowStart = now.Add(-SessionWindow)
	weekly.WindowStart = now.Add(-WeeklyWindow)

	root := filepath.Join(home, ".claude", "projects")
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || filepath.Ext(path) != ".jsonl" {
			return nil
		}
		scanFile(path, &session, &weekly)
		return nil
	})
	if walkErr != nil && !os.IsNotExist(walkErr) {
		return session, weekly, walkErr
	}

	// Entries accumulate per-file in whatever order WalkDir visits files,
	// not chronological order — EstimateResumeTime needs them sorted.
	sortEntries(session.Entries)
	sortEntries(weekly.Entries)

	return session, weekly, nil
}

func sortEntries(entries []Entry) {
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Timestamp.Before(entries[j].Timestamp)
	})
}

func scanFile(path string, session, weekly *WindowUsage) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 256*1024), 10*1024*1024) // tool output can make lines large
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		var entry transcriptLine
		if err := json.Unmarshal(line, &entry); err != nil {
			continue
		}
		if entry.Type != "assistant" || entry.Timestamp.IsZero() {
			continue
		}

		tokens := entry.Message.Usage.sum()
		if tokens == 0 {
			continue
		}

		if !entry.Timestamp.Before(session.WindowStart) {
			session.TotalTokens += tokens
			session.MessageCount++
			session.Entries = append(session.Entries, Entry{Timestamp: entry.Timestamp, Tokens: tokens})
			if entry.Timestamp.After(session.LastActivity) {
				session.LastActivity = entry.Timestamp
			}
		}
		if !entry.Timestamp.Before(weekly.WindowStart) {
			weekly.TotalTokens += tokens
			weekly.MessageCount++
			weekly.Entries = append(weekly.Entries, Entry{Timestamp: entry.Timestamp, Tokens: tokens})
			if entry.Timestamp.After(weekly.LastActivity) {
				weekly.LastActivity = entry.Timestamp
			}
		}
	}
}
