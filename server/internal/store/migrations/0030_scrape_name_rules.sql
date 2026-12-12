CREATE TABLE scrape_name_rules (
    content_type TEXT PRIMARY KEY CHECK (content_type IN ('audiobook', 'music')),
    rules TEXT NOT NULL
);
