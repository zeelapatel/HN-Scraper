package main

import (
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"hn-scraper/activities"
	"hn-scraper/workflows"
	"log"
)

func main() {
	c, err := client.Dial(client.Options{
		HostPort: "localhost:7233",
	})
	if err != nil {
		log.Fatalf("could not connect to Temporal: %v", err)
	}
	defer c.Close()

	// One shared scraper instance so all browser activities share the same session.
	scraper := &activities.HNScraper{}

	w := worker.New(c, workflows.TaskQueue, worker.Options{})
	w.RegisterWorkflow(workflows.HNScraperWorkflow)

	// Registers all HNScraper methods as individual Temporal activities.
	w.RegisterActivity(scraper)

	// SaveTopTwoCommentsActivity is standalone — it only writes to Postgres, no browser needed.
	w.RegisterActivity(activities.SaveTopTwoCommentsActivity)

	err = w.Run(worker.InterruptCh())
	if err != nil {
		log.Fatalf("worker failed: %v", err)
	}
}
