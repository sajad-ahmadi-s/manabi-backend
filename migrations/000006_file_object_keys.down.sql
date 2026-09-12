ALTER TABLE files DROP CONSTRAINT IF EXISTS files_object_key_check;

ALTER TABLE files
    ADD CONSTRAINT files_object_key_check
    CHECK (char_length(object_key) BETWEEN 1 AND 512 AND object_key ~ '^[a-zA-Z0-9/_.-]+$');
