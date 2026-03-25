package workflows

import (
	"go.temporal.io/sdk/workflow"
	"hn-scraper/activities"
	"time"
)

const TaskQueue = "hn-scraper"

type HNScraperInput struct {
	Pages int
}

func HNScraperWorkflow(ctx workflow.Context, input HNScraperInput) error {
	// Each activity gets up to 2 minutes to complete before Temporal retries it.
	ao := workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
	}
	ctx = workflow.WithActivityOptions(ctx, ao)
	logger := workflow.GetLogger(ctx)

	// Nil pointer used only for method references — actual execution runs on the
	// registered *HNScraper instance in the worker, not on this nil value.
	var a *activities.HNScraper

	if err := workflow.ExecuteActivity(ctx, a.StartPlaywrightActivity).Get(ctx, nil); err != nil {
		return err
	}

	if err := workflow.ExecuteActivity(ctx, a.NavigateToHackerNewsActivity).Get(ctx, nil); err != nil {
		return err
	}

	currentPageURL := "https://news.ycombinator.com"
	for i := 0; i < input.Pages; i++ {
		// Scrape the story listing for this page.
		var stories []activities.StoryURL
		if err := workflow.ExecuteActivity(ctx, a.ScrapeHNActivity, currentPageURL).Get(ctx, &stories); err != nil {
			return err
		}

		for _, story := range stories {
			if story.ID == "" {
				continue
			}

			// Navigate to the story's comments page; returns URL for the next activity.
			var commentsURL string
			if err := workflow.ExecuteActivity(ctx, a.NavigateToCommentsActivity, story.ID).Get(ctx, &commentsURL); err != nil {
				return err
			}

			var topTwo []string
			if err := workflow.ExecuteActivity(ctx, a.ScrapeTopTwoCommentsActivity, commentsURL).Get(ctx, &topTwo); err != nil {
				return err
			}

			saveInput := activities.SaveTopCommentsInput{
				Story:      story,
				Comments:   topTwo,
				PageNumber: i + 1,
			}
			if err := workflow.ExecuteActivity(ctx, activities.SaveTopTwoCommentsActivity, saveInput).Get(ctx, nil); err != nil {
				return err
			}

			logger.Info("scraped and saved top comments", "storyID", story.ID, "count", len(topTwo), "page", i+1)
		}

		// Advance to the next HN listing page for the next iteration.
		var nextPageURL string
		if err := workflow.ExecuteActivity(ctx, a.NavigateToNextPageActivity, currentPageURL).Get(ctx, &nextPageURL); err != nil {
			return err
		}
		currentPageURL = nextPageURL
	}

	return nil
}
