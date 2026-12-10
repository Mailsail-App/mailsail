-- +goose Up
-- Extensions the schema relies on. Business tables arrive with M1.
-- pg_trgm backs substring / CJK search alongside tsvector full-text search.
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- +goose Down
DROP EXTENSION IF EXISTS pg_trgm;
