package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"
	"hn-scraper/workflows"
	"go.temporal.io/sdk/client"
)

func main() {
	// Connect to Temporal — it holds workflow state and dispatches tasks to the worker.
	c, err := client.Dial(client.Options{
		HostPort: "localhost:7233",
	})
	if err != nil {
		log.Fatalf("could not connect: %v", err)
	}
	defer c.Close()

	fmt.Print("How many pages to scrape? ")
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Scan()
	pages, err := strconv.Atoi(strings.TrimSpace(scanner.Text()))
	if err != nil || pages < 1 {
		log.Fatalf("invalid number of pages: %q", scanner.Text())
	}

	// Unique ID per run so each execution is identifiable in the Temporal UI.
	workflowID := fmt.Sprintf("hn-scraper-%d", time.Now().Unix())

	// Enqueue the workflow — returns immediately, worker does the actual scraping.
	run, err := c.ExecuteWorkflow(context.Background(), client.StartWorkflowOptions{
		ID:        workflowID,
		TaskQueue: workflows.TaskQueue,
	}, workflows.HNScraperWorkflow, workflows.HNScraperInput{Pages: pages})
	if err != nil {
		log.Fatalf("could not start workflow: %v", err)
	}

	log.Printf("Workflow started. WorkflowID=%s RunID=%s TaskQueue=%s", run.GetID(), run.GetRunID(), workflows.TaskQueue)
}
