ALTER TABLE thread_items
    ADD COLUMN tool_kind integer NOT NULL DEFAULT 0 CHECK (tool_kind BETWEEN 0 AND 9),
    ADD COLUMN tool_preview text NOT NULL DEFAULT '' CHECK (octet_length(tool_preview) <= 2048),
    ADD COLUMN tool_output_bytes integer NOT NULL DEFAULT 0 CHECK (tool_output_bytes BETWEEN 0 AND 1048576),
    ADD COLUMN tool_output_cut boolean NOT NULL DEFAULT false;

CREATE TABLE thread_tool_outputs (
    agent_id text NOT NULL,
    item_number bigint NOT NULL,
    output text NOT NULL CHECK (octet_length(output) BETWEEN 1 AND 1048576),
    PRIMARY KEY (agent_id, item_number),
    FOREIGN KEY (agent_id, item_number) REFERENCES thread_items (agent_id, number) ON DELETE CASCADE
);
