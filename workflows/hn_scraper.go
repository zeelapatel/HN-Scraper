package workflows

import (
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
	"hn-scraper/activities"
)

const TaskQueue = "hn-scraper"

type HNScraperInput struct {
	Pages int
}

func HNScraperWorkflow(ctx workflow.Context, input HNScraperInput) error {
	logger := workflow.GetLogger(ctx)

	// Nil pointer used only for method references — actual execution runs on the
	// registered *HNScraper instance in the worker, not on this nil value.
	var a *activities.HNScraper

	// Browser startup: allow up to 2 minutes, retry up to 3 times with backoff.
	// HeartbeatTimeout means Temporal will fail the activity if it goes 30s
	// without a heartbeat — detects hangs that don't produce errors.
	browserCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		HeartbeatTimeout:    30 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    2 * time.Second,
			BackoffCoefficient: 2.0,
			MaximumInterval:    30 * time.Second,
			MaximumAttempts:    3,
		},
	})

	// Navigation: page loads should complete in 1 minute. Retried up to 5 times
	// with exponential backoff — transient network issues are common.
	navCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 1 * time.Minute,
		HeartbeatTimeout:    20 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    time.Second,
			BackoffCoefficient: 2.0,
			MaximumInterval:    20 * time.Second,
			MaximumAttempts:    5,
		},
	})

	// Scraping (DOM extraction): fast operations, 30s is generous. Retry freely —
	// selector failures are usually transient (page not fully rendered).
	scrapeCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		HeartbeatTimeout:    15 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    time.Second,
			BackoffCoefficient: 1.5,
			MaximumInterval:    10 * time.Second,
			MaximumAttempts:    5,
		},
	})

	// DB writes: fast, idempotent (upsert), retry aggressively.
	dbCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    500 * time.Millisecond,
			BackoffCoefficient: 2.0,
			MaximumInterval:    10 * time.Second,
			MaximumAttempts:    10,
		},
	})

	if err := workflow.ExecuteActivity(browserCtx, a.StartPlaywrightActivity).Get(ctx, nil); err != nil {
		return err
	}

	if err := workflow.ExecuteActivity(navCtx, a.NavigateToHackerNewsActivity).Get(ctx, nil); err != nil {
		return err
	}

	currentPageURL := "https://news.ycombinator.com"
	for i := 0; i < input.Pages; i++ {
		var stories []activities.StoryURL
		if err := workflow.ExecuteActivity(navCtx, a.ScrapeHNActivity, currentPageURL).Get(ctx, &stories); err != nil {
			return err
		}

		for _, story := range stories {
			if story.ID == "" {
				continue
			}

			var commentsURL string
			if err := workflow.ExecuteActivity(navCtx, a.NavigateToCommentsActivity, story.ID).Get(ctx, &commentsURL); err != nil {
				return err
			}

			var topTwo []string
			if err := workflow.ExecuteActivity(scrapeCtx, a.ScrapeTopTwoCommentsActivity, commentsURL).Get(ctx, &topTwo); err != nil {
				return err
			}

			saveInput := activities.SaveTopCommentsInput{
				Story:      story,
				Comments:   topTwo,
				PageNumber: i + 1,
			}
			if err := workflow.ExecuteActivity(dbCtx, activities.SaveTopTwoCommentsActivity, saveInput).Get(ctx, nil); err != nil {
				return err
			}

			logger.Info("scraped and saved top comments", "storyID", story.ID, "count", len(topTwo), "page", i+1)
		}

		var nextPageURL string
		if err := workflow.ExecuteActivity(navCtx, a.NavigateToNextPageActivity, currentPageURL).Get(ctx, &nextPageURL); err != nil {
			return err
		}
		currentPageURL = nextPageURL
	}

	return nil
}
