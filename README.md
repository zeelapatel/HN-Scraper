# HN Scraper

Scrapes Hacker News stories and top 2 comments per story, storing results in Postgres.
Each browser action runs as a discrete Temporal activity so any failure is automatically retried.

## Stack
- Go
- Temporal (workflow orchestration)
- Playwright (headless Chromium)
- PostgreSQL 16

## Prerequisites
- Go
- Docker

## How to run

1. Start infrastructure:
   ```
   docker compose up -d
   ```

2. Apply the database schema (uses Docker, no local psql needed):
   ```
   docker exec -i hn-scraper-postgres-1 psql -U temporal -d temporal < db/schema.sql
   ```

3. Install Playwright browsers (one-time):
   ```
   go run github.com/playwright-community/playwright-go/cmd/playwright@latest install --with-deps chromium
   ```

4. Start the worker:
   ```
   go run ./worker/main.go
   ```

5. In a new terminal, trigger a workflow (Enter page count):
   ```
   go run ./cmd/trigger/main.go
   ```

Temporal UI is available at http://localhost:8080

## Design Decisions

**Shared browser session via Activity Struct**
All browser activities are methods on a single `HNScraper` struct registered in the worker.
This means one Playwright browser stays open across all activities instead of launching a new one per call.

**`ensurePage()` for self-recovery**
Called at the start of every browser activity. If the browser isn't running, it boots one before proceeding. This means every activity can recover on its own — no activity assumes a previous one already set up the browser.

**Explicit URL passing between activities**
`NavigateToCommentsActivity` returns the URL it navigated to, and `ScrapeTopTwoCommentsActivity` accepts it as an argument. This means each activity can re-navigate independently if needed — they don't rely on shared in-memory state that could be lost on a restart.

**Upsert instead of insert**
`SaveTopTwoCommentsActivity` uses `ON CONFLICT DO UPDATE` so Temporal retries are safe — running the same activity twice produces the same result without duplicates.

## What I noticed and fixed

**0. "Top two comments" included replies**

Previously used `.comment-tree .commtext` which returns all comments in DOM order — so if the top comment had a reply, we'd get the top comment and its reply, not the top two root-level comments.

Fix: iterate `tr.athing.comtr` rows and check the indent spacer (`td.ind img[width="0"]`). Only width `"0"` means root-level. Replies have width `"40"`, `"80"`, etc. Now we correctly skip replies and grab the first two top-level comments.



**1. `ensurePage()` only checked for nil — not for a dead browser**

The original check was `if s.page != nil { return nil }`. That works if the worker restarts (because the struct resets to nil). But if the browser process itself crashed while the worker kept running, `s.page` is still non-nil — pointing at a dead object. Every retry would pass the check and then fail trying to use the dead browser.

Fix: also check `browser.IsConnected()`. If the browser is gone, tear everything down and start fresh.

**2. No retry policy**

Temporal was retrying failed activities forever with no backoff. A broken page could hammer HN indefinitely.

Fix: each activity type now has explicit `MaximumAttempts`, `InitialInterval`, and `BackoffCoefficient`. Different limits for different jobs — DB writes retry more aggressively (upsert makes it safe), browser startup retries less.

**3. No heartbeating — Temporal couldn't detect stuck activities**

If Playwright hung waiting for a page to load, the activity would just sit there silently until the 2-minute timeout expired. Temporal had no way to know it was stuck vs. slow.

Fix: every browser activity calls `activity.RecordHeartbeat()`. With `HeartbeatTimeout` set, Temporal now fails and retries a stuck activity within 15–30 seconds instead of waiting the full timeout.

## Proof of Run

2 pages scraped

![Workflow Summary](output/Screenshot%202026-03-24%20234800.png)
![Activity Timeline](output/Screenshot%202026-03-24%20234841.png)

Full Temporal event history export: `output/d3a96a0c-f1f9-4ef5-848b-708ff5370bde_events.json`
