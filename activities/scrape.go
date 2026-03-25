package activities

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/playwright-community/playwright-go"
	"go.temporal.io/sdk/activity"
)

type StoryURL struct {
	ID    string
	Title string
	URL   string
}

const hnBaseURL = "https://news.ycombinator.com"

// HNScraper holds a shared Playwright browser session across all activities.
type HNScraper struct {
	pw      *playwright.Playwright
	browser playwright.Browser
	page    playwright.Page
}

// ensurePage lazily initializes the browser, or re-initializes it if the browser
// process has crashed. Called at the start of every activity so any activity can
// independently recover — whether the worker restarted or the browser process died.
func (s *HNScraper) ensurePage() error {
	// browser.IsConnected() returns false if the browser process has crashed.
	// s.page != nil only tells us a page was created, not that the browser is still alive.
	if s.page != nil && s.browser != nil && s.browser.IsConnected() {
		return nil
	}

	// Tear down whatever remains of the dead session before starting fresh.
	if s.browser != nil {
		s.browser.Close()
		s.browser = nil
	}
	if s.pw != nil {
		s.pw.Stop()
		s.pw = nil
	}
	s.page = nil

	pw, err := playwright.Run()
	if err != nil {
		return fmt.Errorf("could not start playwright: %w", err)
	}
	s.pw = pw

	browser, err := pw.Chromium.Launch(playwright.BrowserTypeLaunchOptions{
		Headless: playwright.Bool(true),
	})
	if err != nil {
		return fmt.Errorf("could not launch browser: %w", err)
	}
	s.browser = browser

	page, err := browser.NewPage()
	if err != nil {
		return fmt.Errorf("could not create page: %w", err)
	}

	s.page = page
	return nil
}

// StartPlaywrightActivity is the explicit "boot the browser" step.
// Forces a fresh session — sets page nil so ensurePage always re-initializes.
func (s *HNScraper) StartPlaywrightActivity(ctx context.Context) error {
	activity.RecordHeartbeat(ctx, "starting browser")
	// Force re-initialization even if a previous session exists.
	if s.browser != nil {
		s.browser.Close()
		s.browser = nil
	}
	if s.pw != nil {
		s.pw.Stop()
		s.pw = nil
	}
	s.page = nil
	return s.ensurePage()
}

// NavigateToHackerNewsActivity navigates the browser to the HN homepage.
func (s *HNScraper) NavigateToHackerNewsActivity(ctx context.Context) error {
	activity.RecordHeartbeat(ctx, "navigating to HN")
	if err := s.ensurePage(); err != nil {
		return err
	}
	_, err := s.page.Goto(hnBaseURL, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateNetworkidle,
	})
	return err
}

// ScrapeHNActivity navigates to the listing page and returns all stories on it.
func (s *HNScraper) ScrapeHNActivity(ctx context.Context, pageURL string) ([]StoryURL, error) {
	activity.RecordHeartbeat(ctx, "scraping listing", pageURL)
	if err := s.ensurePage(); err != nil {
		return nil, err
	}
	_, err := s.page.Goto(pageURL, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateNetworkidle,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to navigate to listing: %w", err)
	}
	return scrapeCurrentPage(s.page)
}

// NavigateToCommentsActivity navigates to a story's comments page.
// Returns the URL so the next activity can re-navigate if the worker restarted.
func (s *HNScraper) NavigateToCommentsActivity(ctx context.Context, storyID string) (string, error) {
	activity.RecordHeartbeat(ctx, "navigating to comments", storyID)
	if err := s.ensurePage(); err != nil {
		return "", err
	}
	commentsURL := fmt.Sprintf("%s/item?id=%s", hnBaseURL, storyID)
	_, err := s.page.Goto(commentsURL, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateNetworkidle,
	})
	if err != nil {
		return "", fmt.Errorf("failed to navigate to comments for story %s: %w", storyID, err)
	}
	return commentsURL, nil
}

// ScrapeTopTwoCommentsActivity navigates to commentsURL and extracts the top two comments.
// Takes the URL explicitly so it can self-recover if the browser session was reset.
func (s *HNScraper) ScrapeTopTwoCommentsActivity(ctx context.Context, commentsURL string) ([]string, error) {
	activity.RecordHeartbeat(ctx, "scraping comments", commentsURL)
	if err := s.ensurePage(); err != nil {
		return nil, err
	}
	_, err := s.page.Goto(commentsURL, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateNetworkidle,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to navigate to comments URL: %w", err)
	}
	return scrapeTopTwoComments(s.page)
}

// NavigateToNextPageActivity navigates back to the listing page and returns the next page URL.
// Must re-navigate to the listing because the browser is on the last story's comments page.
func (s *HNScraper) NavigateToNextPageActivity(ctx context.Context, currentListingURL string) (string, error) {
	activity.RecordHeartbeat(ctx, "navigating to next page", currentListingURL)
	if err := s.ensurePage(); err != nil {
		return "", err
	}
	_, err := s.page.Goto(currentListingURL, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateNetworkidle,
	})
	if err != nil {
		return "", fmt.Errorf("failed to navigate to listing page: %w", err)
	}
	return navigateToNextPage(s.page)
}

// --- page-level helpers ---

// scrapeCurrentPage extracts story ID, title, and URL from the HN listing.
// HN marks each story row with class "athing" and the story link sits in ".titleline > a".
func scrapeCurrentPage(page playwright.Page) ([]StoryURL, error) {
	storyRows, err := page.Locator("tr.athing").All()
	if err != nil {
		return nil, fmt.Errorf("failed to get story rows: %w", err)
	}

	var stories []StoryURL
	for _, row := range storyRows {
		id, _ := row.GetAttribute("id")
		link := row.Locator(".titleline > a").First()
		title, _ := link.InnerText()
		href, _ := link.GetAttribute("href")
		stories = append(stories, StoryURL{ID: id, Title: strings.TrimSpace(title), URL: href})
	}
	return stories, nil
}

// scrapeTopTwoComments extracts the text of the first two root-level comments.
// Replies are excluded — HN marks indent level via width on a spacer img inside
// td.ind: width="0" means root-level, width="40"/"80"/etc. means a reply.
func scrapeTopTwoComments(page playwright.Page) ([]string, error) {
	rows, err := page.Locator("tr.athing.comtr").All()
	if err != nil {
		return nil, fmt.Errorf("failed to locate comment rows: %w", err)
	}

	var comments []string
	for _, row := range rows {
		if len(comments) == 2 {
			break
		}

		width, err := row.Locator("td.ind img").GetAttribute("width")
		if err != nil || width != "0" {
			continue // reply — skip
		}

		text, err := row.Locator(".commtext").InnerText()
		if err != nil {
			return nil, fmt.Errorf("failed reading comment text: %w", err)
		}
		comments = append(comments, strings.TrimSpace(text))
	}
	return comments, nil
}

// navigateToNextPage reads HN's "More" link and returns its absolute URL.
func navigateToNextPage(page playwright.Page) (string, error) {
	moreLink := page.Locator("a.morelink").First()
	href, err := moreLink.GetAttribute("href")
	if err != nil {
		return "", fmt.Errorf("failed to read more link: %w", err)
	}
	if href == "" {
		return "", fmt.Errorf("next page link not found")
	}

	// HN's "More" href is relative (e.g. "/news?p=2"), resolve it to a full URL.
	nextURL, err := url.Parse(href)
	if err != nil {
		return "", fmt.Errorf("failed to parse next page URL: %w", err)
	}
	baseURL, _ := url.Parse(hnBaseURL)
	return baseURL.ResolveReference(nextURL).String(), nil
}
