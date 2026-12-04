-- Existing references keep their order and format. A file pointer uses the file: prefix.
COMMENT ON COLUMN thread_items.message_references IS
    'Ordered message references. File pointers are base64url-encoded MessageFileReference values prefixed by file:.';
