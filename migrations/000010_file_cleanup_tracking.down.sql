DROP INDEX IF EXISTS files_cleanup_index;
ALTER TABLE files DROP COLUMN IF EXISTS storage_cleaned_at;
