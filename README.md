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

**`ensurePage()` for worker restart recovery**
If the worker restarts mid-workflow, Temporal skips already-completed activities and resumes from the pending one. The new worker instance has no browser open. `ensurePage()` detects this (`s.page == nil`) and re-initializes the browser before the activity runs, so no activity assumes the browser was set up by a previous step.

**Explicit URL passing between activities**
`NavigateToCommentsActivity` returns the URL it navigated to, and `ScrapeTopTwoCommentsActivity` accepts it as an argument. This means each activity can re-navigate independently if needed — they don't rely on shared in-memory state that could be lost on a restart.

**Upsert instead of insert**
`SaveTopTwoCommentsActivity` uses `ON CONFLICT DO UPDATE` so Temporal retries are safe — running the same activity twice produces the same result without duplicates.

## Proof of Run

2 pages scraped

![Workflow Summary](output/Screenshot%202026-03-24%20234800.png)
![Activity Timeline](output/Screenshot%202026-03-24%20234841.png)

Full Temporal event history export: `output/d3a96a0c-f1f9-4ef5-848b-708ff5370bde_events.json`

## What I'd improve 

- Per-story error handling: currently one failed story fails the entire workflow. The inner loop should catch errors per story, log them, and `continue` so the rest of the page is still scraped.
- Explicit retry policy with `MaximumAttempts` so a permanently broken story page doesn't block the workflow indefinitely.
