<div align="center">

# SpotUsage

**Know exactly how much Claude quota you have left — and actually use all of it.**

A local usage monitor, menu-bar gauge, and work scheduler for Claude Code
subscriptions. Reads the same numbers Claude Code sees, forecasts when you'll
run out, tells you when you're leaving quota unspent, and keeps long jobs
running across quota resets while you sleep.

`macOS` · `Go + Electron` · `no API keys` · `no telemetry` · `runs entirely on your machine`

</div>

---

## Why this exists

A Claude subscription gives you a fixed allowance per rolling window — 5 hours
and 7 days — and **unused allowance does not carry over**. That creates two
opposite failure modes, and most tools only address one:

|                        | The problem                                      | What SpotUsage does                                                  |
| ---------------------- | ------------------------------------------------ | -------------------------------------------------------------------- |
| **Running out**        | You hit the limit mid-task and lose your flow    | Forecasts the moment you'll hit it, and pauses traffic before you do |
| **Leaving it unspent** | Your window resets with 60% unused, gone forever | Tells you there's room, and can start queued work with it            |

The second one is the reason this project exists. Every comparable monitor
answers "am I about to run out?" — none answer "am I wasting what I paid for?"

## What you get

**A menu-bar gauge** showing session and weekly usage as concentric rings, with
both percentages readable at a glance.

**Pace guidance** under every usage bar, in plain language:

```
○  Only 3.2 points/hour against 18.5 sustainable — about 61 points will
   expire unused in 3h20m. Room to start heavier work.

▲  Using 42.1 points/hour — you hit 75% around 4:15pm, before the 6:02pm reset.
```

**A gateway proxy** in front of `api.anthropic.com` that returns a clean 429
with `Retry-After` once you cross your threshold, so you stop _before_ burning
the window rather than after.

**A job scheduler** (`/cron`) that breaks large work into tasks, pauses at your
threshold, and resumes the moment quota returns — surviving reboots, because a
watcher relaunches the session rather than holding a process open.

## How it reads your usage

This is what makes SpotUsage accurate, and it's worth understanding because
it's what most tools get wrong.

Claude Code hands its own status line the authoritative rate-limit numbers on
every render. SpotUsage captures that payload and reads it from a local file:

```
Claude Code ──stdin──▶ your statusline ──writes──▶ ~/.claude/spotusage-rate-limits.json
                                                            │
                                    backend reads ◀─────────┘   (no network, no lag)
```

**Three sources, in order of preference:**

| Source       | Freshness          | Notes                                                        |
| ------------ | ------------------ | ------------------------------------------------------------ |
| `statusline` | Instant            | Authoritative, local file read, can never be rate-limited    |
| `live`       | Up to 30 min stale | Undocumented OAuth endpoint; throttled, backs off after 429s |
| `estimated`  | Approximate        | Local transcript token-sum; used only when both above fail   |

The dashboard tells you which is in use. Earlier versions polled the OAuth
endpoint as the _primary_ source, which meant the tray could sit half an hour
behind reality during a backoff. The status-line path removed that entirely.

---

## Install

**Requirements:** macOS, Go 1.25+, Node 18+, and Claude Code **2.1.x or newer**
(older versions don't send `rate_limits` to the status line).

```bash
git clone https://github.com/amarbabu/spotUsage.git
cd spotUsage
make install       # dependencies
make build         # backend, CLI, and desktop app
make setup-claude  # start the daemon and point Claude Code at it
```

Verify:

```bash
./bin/spotusage status
./bin/spotusage doctor    # diagnoses a broken setup
```

### Wire up the status line (recommended)

This is what gives you zero-lag numbers. Add to your status line script,
immediately after you read stdin:

```bash
#!/bin/bash
input=$(cat)

# Publish rate limits for SpotUsage. Atomic write; failures are ignored so
# your status line always renders.
if [ -n "$input" ]; then
    _tmp="$HOME/.claude/.spotusage-rate-limits.json.tmp.$$"
    if printf '%s' "$input" | jq -c --argjson now "$(date +%s)" \
        '{captured_at: $now, five_hour: .rate_limits.five_hour, seven_day: .rate_limits.seven_day}
         | select(.five_hour != null and .seven_day != null)' \
        > "$_tmp" 2>/dev/null && [ -s "$_tmp" ]; then
        mv -f "$_tmp" "$HOME/.claude/spotusage-rate-limits.json"
    fi
    rm -f "$_tmp" 2>/dev/null
fi
```

Confirm it worked — `usage_source` should read `statusline`:

```bash
curl -s localhost:8000/api/status | jq .usage_source
```

If it says `live` or `estimated`, the file is missing or stale. Samples older
than 15 minutes are rejected on purpose: the windows keep rolling while a quiet
machine leaves the file untouched, and stale numbers skew _high_, which would
keep the gateway blocking quota you'd already gotten back.

---

## Usage

### Everyday commands

```bash
spotusage status            # current usage, thresholds, gateway state
spotusage watch             # live-updating terminal view
spotusage web               # open the dashboard
spotusage doctor            # check the whole setup
```

### Set your thresholds

```bash
spotusage config set --session-threshold 80 --weekly-threshold 90
spotusage config get
```

Thresholds are where the gateway _pauses_, not where Claude cuts you off —
leaving headroom means an in-flight task can still finish.

### Route traffic through the gateway

```bash
eval "$(spotusage env)"        # export ANTHROPIC_BASE_URL for this shell
spotusage exec -- claude       # or scope it to a single command
```

### Long jobs that outlive your quota

```bash
spotusage cron status --json          # queue in priority order
spotusage cron reorder <job-id> up
```

Inside Claude Code, `/cron <description>` breaks work into tasks and paces it
against your quota. Up to 5 jobs queue at once. Two independent settings govern
what happens when quota runs out:

| Setting                  | Default | What it does                                           |
| ------------------------ | ------- | ------------------------------------------------------ |
| `--auto-resume-sessions` | off     | Resumes work **you started** when quota returns        |
| `--auto-dispatch`        | off     | Starts **queued** jobs on its own when headroom exists |

Turning on auto-resume is the one most people want:

```bash
spotusage config set --auto-resume-sessions true
```

```bash
spotusage config set --auto-dispatch true --auto-dispatch-min-headroom 25
```

> **Read this before enabling auto-dispatch.** Auto-resume continues work you
> chose to start. Auto-dispatch is different: it spawns a Claude session that
> spends quota and edits a working tree with **nobody watching**. It is off by
> default deliberately, and refuses to start anything unless _all_ of these
> hold — no other job is active, the gateway isn't blocking, the job has a
> recorded working directory, and both axes have at least
> `--auto-dispatch-min-headroom` points to spare (default 20).

---

## Dashboard

```bash
make dev     # desktop app with hot reload
```

The tray gauge shows both windows as concentric rings. If a gauge render fails,
the numbers fall back to the tray _title_ — a stale bitmap has the percentages
baked into it and would otherwise misreport silently.

---

## Configuration reference

| Flag                           | Default | Purpose                                               |
| ------------------------------ | ------- | ----------------------------------------------------- |
| `--session-threshold`          | 75      | Percent of the 5-hour window where the gateway pauses |
| `--weekly-threshold`           | 75      | Same for the 7-day window                             |
| `--session-threshold-enabled`  | true    | Turn the session axis off entirely                    |
| `--weekly-threshold-enabled`   | true    | Turn the weekly axis off entirely                     |
| `--auto-resume-sessions`       | false   | Resume any blocked session when quota resets          |
| `--auto-dispatch`              | false   | Auto-start queued `/cron` jobs (see warning above)    |
| `--auto-dispatch-min-headroom` | 20      | Points required below both thresholds to dispatch     |
| `--cron-durable-resume`        | false   | Watcher that resumes `/cron` work across reboots      |
| `--refresh-interval`           | 600     | Seconds between background usage scans                |

Full list: `spotusage config set --help`.

---

## Architecture

```
┌──────────────┐   rate_limits    ┌─────────────────┐
│  Claude Code │─────────────────▶│   status line   │
└──────┬───────┘                  └────────┬────────┘
       │ requests                          │ JSON file
       ▼                                   ▼
┌──────────────┐                  ┌─────────────────┐
│   Gateway    │◀────blocks on────│   Go backend    │
│    :8080     │     threshold    │      :8000      │
└──────┬───────┘                  └────────┬────────┘
       │                                   │
       ▼                          ┌────────┴────────┐
  api.anthropic.com               ▼                 ▼
                               SQLite        Electron tray
```

| Component     | Path                    | Role                                                |
| ------------- | ----------------------- | --------------------------------------------------- |
| Backend       | `backend/`              | Usage resolution, gateway proxy, REST API, watchers |
| Pace engine   | `backend/pace/`         | Burn rate, forecasts, headroom verdicts             |
| Usage sources | `backend/claudeusage/`  | Status-line reader and OAuth fallback               |
| Dispatcher    | `backend/dispatcher.go` | Auto-start of queued jobs                           |
| CLI           | `cli/`                  | The `spotusage` command                             |
| Desktop app   | `frontend/`             | Tray gauge and dashboard                            |

## Development

```bash
make test          # Go + CLI test suites
make dev-backend   # backend with reload
make dev           # desktop app
```

## Troubleshooting

**`usage_source` isn't `statusline`** — the JSON file is missing or older than
15 minutes. Check `~/.claude/spotusage-rate-limits.json` and confirm your status
line runs the snippet above. Claude Code must be 2.1.x+.

**Numbers disagree with `/usage`** — check `usage_source` first. `estimated`
means both authoritative paths failed; it's a local approximation and _will_
drift.

**Auto-dispatch never starts anything** — check `~/.spotUsage/backend.log` for a
"holding job" line naming the reason. Jobs created before this feature existed
have no recorded working directory and are skipped rather than run in a guessed
location.

**Gateway won't block** — confirm the axis is enabled and that traffic is
actually routed: `echo $ANTHROPIC_BASE_URL` should point at `:8080`.

## Related projects

SpotUsage borrows from, and is indebted to, several excellent tools:

- [Claude-Code-Usage-Monitor](https://github.com/Maciek-roboblog/Claude-Code-Usage-Monitor) — burn-rate analytics and P90 limit detection
- [Headroom](https://github.com/patwalls/headroom) — the status-line-writes-a-file menu-bar architecture
- [claude-code-statusline](https://github.com/ohugonnot/claude-code-statusline) — discovered the OAuth usage endpoint used here as fallback
- [claude-auto-retry](https://github.com/cheapestinference/claude-auto-retry) — post-reset margin buffer and backoff strategy

What SpotUsage adds on top: an enforcing gateway, a durable job queue, and
under-use guidance.

## License

MIT. Uses an undocumented Anthropic endpoint as a _fallback_ source — no
stability guarantee, and every failure falls through to another source rather
than breaking.
