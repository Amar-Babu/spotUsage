---
name: cron
description: |
    Autonomous task scheduler that breaks large work into chunks, paces itself
    against Claude session/weekly usage (stops at 70%, resumes automatically at
    reset), and tracks durable progress in SpotUsage's SQLite queue. Use for
    large multi-step tasks where usage limits might otherwise interrupt work.
version: '1.0'
---

# /cron — Autonomous Work Scheduler

This skill allows you to work through large, multi-step tasks while respecting your Claude usage quotas. When your session or weekly usage approaches 70%, the scheduler will pause, go to sleep, and wake itself automatically at the exact quota reset time to resume work.

## Setup

Before using /cron for the first time, verify that your usage thresholds are set to 70%:

```bash
spotusage config get
```

If the output shows `session_threshold_percentage: 75` or similar (anything other than 70), update both thresholds:

```bash
spotusage config set --session-threshold 70 --weekly-threshold 70
```

This ensures the scheduler will pause at 70% usage, giving you margin before hitting 100%.

## How It Works

1. **Create a job** — Start work by creating a cron job with a description of what you're trying to accomplish:

    ```bash
    spotusage cron start "implement feature X"
    ```

    This returns a `job_id` like `a1b2c3d4e5f6...`. You'll use this ID throughout.

2. **Plan the work** — Use the standard TodoWrite tool to create a checklist of all the steps needed to complete the job. Break the work into logical chunks — each chunk becomes one task that the scheduler will track independently.

3. **Register tasks** — For each item in your checklist, register it with the scheduler so your work is durable:

    ```bash
    spotusage cron add-task <job-id> "step 1: understand the requirements"
    spotusage cron add-task <job-id> "step 2: write the implementation"
    spotusage cron add-task <job-id> "step 3: write tests"
    ```

4. **Work through tasks** — Before starting each task, check the current status to ensure nothing has blocked you:

    ```bash
    spotusage status --json
    ```

    Look at `is_blocked` and whichever of `session_resume_at` / `weekly_resume_at` is present.

    - **If NOT blocked**: Do the work for the current task, then mark it as done:

        ```bash
        spotusage cron set-status <task-id> done
        ```

        Continue to the next task.

    - **If blocked**: Record your current session ID (you can get this by running `claude agents --json` and looking for the session ID), then tell the scheduler to sleep:
        ```bash
        spotusage cron set-status <task-id> sleeping \
          --resume-at <whichever-of-session_resume_at-or-weekly_resume_at-is-later> \
          --session-id <your-session-id>
        ```
        Then call `ScheduleWakeup()` with the same resume time and prompt it to resume the /cron job:
        ```python
        # Schedule wake-up at the computed resume time
        ScheduleWakeup(delaySeconds=<calculated-seconds>, prompt="resume /cron job <job-id>")
        ```
        End the turn. The skill will wake up at the exact reset time and resume where it left off.

5. **On resume** (whether via the in-session ScheduleWakeup or the durable watcher) — **Always** verify the job status before assuming anything:

    ```bash
    spotusage cron status <job-id>
    ```

    Trust the database's view of what's left to do, not your memory. Then continue with the next incomplete task.

6. **Completion** — Once all tasks are marked `done`, the job's status automatically becomes `completed`. The scheduler is done.

## Key Discipline

- **Never guess after waking up.** Always call `spotusage cron status` to learn what's actually left to do. This is the same "verify, don't guess" discipline the gateway uses for Retry-After headers.
- **Commit to 70% thresholds.** The gateway and the skill must agree on when to block. Use `spotusage config get` to double-check before starting.
- **One task at a time.** Work through tasks sequentially. The skill doesn't parallelize (Phase 1 design). Finish one, mark it done, move to the next.
- **Session ID matters for durability.** If Milestone B (the durable watcher) is enabled, recording your current session ID lets the backend resume this exact session even if you quit Claude Code or reboot. If you forget the ID, the skill can't wake itself; document it.

## Example

```
User: /cron implement a new feature that needs 5 steps

[Skill uses TodoWrite to plan the work]

Steps:
1. Analyze requirements
2. Design the architecture
3. Implement core logic
4. Write tests
5. Document and polish

[Skill registers tasks]

Task ID: abc123 (Analyze requirements)
Task ID: def456 (Design the architecture)
Task ID: ghi789 (Implement core logic)
Task ID: jkl012 (Write tests)
Task ID: mno345 (Document and polish)

[Skill checks status]
is_blocked: false

[Skill works through task 1]
— analyzes requirements, documents findings —

[Mark task 1 done]
spotusage cron set-status abc123 done

[Skill works through task 2]
— designs architecture —

[Check status before continuing]
is_blocked: true
weekly_resume_at: 2026-07-11T08:00:00Z

[Skill records current session ID and sleeps]
spotusage cron set-status def456 sleeping \
  --resume-at 2026-07-11T08:00:00Z \
  --session-id <current-session>

ScheduleWakeup(delaySeconds=50400, prompt="resume /cron job <job-id>")

[End turn. Wake-up scheduled for tomorrow 8am]

[Next day, 8am: Skill resumes automatically]

[Skill checks status first]
spotusage cron status <job-id>

Status: running
[Task def456 is still sleeping, others queued]

Wait, usage has reset. Check status again:
spotusage status --json

is_blocked: false

[Resume work on task 2]
— continue designing architecture —

spotusage cron set-status def456 done

[Continue with tasks 3, 4, 5 until completion]
```

## Debugging

- **Job stuck?** Run `spotusage cron status <job-id> --json` to see the full state, including error messages.
- **Wrong threshold?** `spotusage config get | grep threshold` — should be 70/70.
- **Manual reset?** If the scheduler gets stuck, you can manually set a task's status: `spotusage cron set-status <task-id> error --error "manually cancelled"` to skip to the next one.
- **No watcher?** If Milestone B is not enabled, the durable watcher won't fire. The scheduler relies on in-session ScheduleWakeup only. If Claude Code quits before the wake-up time, you'll need to manually resume: `claude agents --json` to find your session, then `/cron resume <job-id>`.

## Works the same from Claude Code's /remote-control

`/cron`'s only durable state is the SQLite queue (job/task IDs, priority,
status) — no session- or terminal-specific state. A session driven via
Claude Code's `/remote-control` (phone/claude.ai) still executes tools on
your own machine, so `spotusage cron ...` resolves the backend at
`localhost:8000` exactly the same as a local terminal session. No special
handling needed either way.

## Troubleshooting

- **"queue is full (5 active jobs max)"** — Up to 5 jobs can be active (queued/running/sleeping/waiting) at once, ordered as a priority queue. Finish, error-mark, or reorder existing jobs to make room: `spotusage cron reorder <job-id> up|down` moves a job one position; `spotusage cron status --json` shows current queue order (array position = queue position). Each job is worked independently by its own session/task IDs, so multiple jobs coexisting doesn't require any special handling beyond passing the right job ID to each command.
- **Resume time in the past?** If the database's resume_at is before now, the watcher fires immediately on its next poll. If you manually invoke the skill, it resumes right away.
- **Session ID not found?** If the durable watcher tries to resume and the session ID is invalid, it logs an error and marks the task as errored. You can then manually retry with a valid session ID or resume interactively.
