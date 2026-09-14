ALTER TABLE files ADD COLUMN storage_cleaned_at TIMESTAMPTZ;
CREATE INDEX files_cleanup_index ON files(storage_cleaned_at) WHERE state = 'deleted' OR state = 'reserved';
