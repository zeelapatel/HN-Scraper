package activities

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"time"

	_ "github.com/lib/pq"
)

type SaveTopCommentsInput struct {
	Story      StoryURL
	Comments   []string
	PageNumber int
}

func getPostgresDSN() string {
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		return dsn
	}
	return "postgres://temporal:temporal@127.0.0.1:55432/temporal?sslmode=disable"
}

// SaveTopTwoCommentsActivity writes the top comments for one story to Postgres.
// Uses UPSERT so Temporal retries are safe — re-running produces the same result.
func SaveTopTwoCommentsActivity(ctx context.Context, input SaveTopCommentsInput) error {
	db, err := sql.Open("postgres", getPostgresDSN())
	if err != nil {
		return fmt.Errorf("failed to open postgres connection: %w", err)
	}
	defer db.Close()

	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("failed to ping postgres: %w", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	// ON CONFLICT ensures both comment rows for a story are written atomically.
	// If this activity is retried, the existing rows are updated rather than duplicated.
	stmt := `
		INSERT INTO comments (
			story_id,
			story_title,
			story_url,
			comment_text,
			comment_rank,
			page_number,
			scraped_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (story_id, page_number, comment_rank)
		DO UPDATE SET
			story_title  = EXCLUDED.story_title,
			story_url    = EXCLUDED.story_url,
			comment_text = EXCLUDED.comment_text,
			scraped_at   = EXCLUDED.scraped_at
	`

	now := time.Now().UTC()
	limit := len(input.Comments)
	if limit > 2 {
		limit = 2
	}

	for i := 0; i < limit; i++ {
		if _, err := tx.ExecContext(
			ctx,
			stmt,
			input.Story.ID,
			input.Story.Title,
			input.Story.URL,
			input.Comments[i],
			i+1, // comment_rank: 1 = top comment, 2 = second comment
			input.PageNumber,
			now,
		); err != nil {
			return fmt.Errorf("failed to upsert comment rank %d for story %s: %w", i+1, input.Story.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}
