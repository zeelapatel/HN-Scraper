CREATE TABLE IF NOT EXISTS comments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    story_id TEXT NOT NULL,
    story_title TEXT NOT NULL,
    story_url TEXT NOT NULL,
    comment_text TEXT NOT NULL,
    comment_rank SMALLINT NOT NULL,
    page_number INTEGER NOT NULL,
    scraped_at TIMESTAMPTZ DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS comments_story_page_rank_uq
ON comments (story_id, page_number, comment_rank);