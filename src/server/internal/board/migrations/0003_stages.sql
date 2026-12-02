-- Stage 1, part 3, sprint B: gates and phases. A fix sprint and its reason, the owner's move past
-- an unmet gate, and the phase of each project with the outputs that its moves carried.

-- A fix sprint has a reason of at most 1,024 bytes, and another sprint has none.
ALTER TABLE sprints
    ADD COLUMN fix boolean NOT NULL DEFAULT false,
    ADD COLUMN fix_reason text,
    ADD CONSTRAINT sprints_fix CHECK (
        fix = (fix_reason IS NOT NULL)
        AND (fix_reason IS NULL OR octet_length(fix_reason) BETWEEN 1 AND 1024)
    );

-- True when the owner moved a sprint past a gate that was not met.
ALTER TABLE sprint_outputs ADD COLUMN gate_overridden boolean NOT NULL DEFAULT false;

-- The phase of a project. A project has a row from the first write that needs its phase, and the
-- row keeps a copy of the project's effective workflow from that moment, as a sprint does.
CREATE TABLE project_stages (
    project_id text PRIMARY KEY,
    -- The repository of the project, kept for the watch of every project's stage.
    repository_id text NOT NULL,
    phase_id text NOT NULL,
    phase_entered_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    -- The SHA-256 of the copy of the workflow in workflow_copies that the project keeps.
    workflow_sha256 bytea NOT NULL,
    -- True while the owner's agreement of the end result holds. The gate end_result_agreed reads it.
    end_result_agreed boolean NOT NULL DEFAULT false,
    CONSTRAINT project_stages_fields CHECK (
        octet_length(phase_id) BETWEEN 1 AND 64
        AND octet_length(workflow_sha256) = 32
    )
);

-- An output that a move of a project carried. Outputs are numbered within their project.
CREATE TABLE project_outputs (
    project_id text NOT NULL REFERENCES project_stages (project_id) ON DELETE CASCADE,
    number integer NOT NULL,
    -- The phase that the move left.
    phase_id text NOT NULL,
    text text NOT NULL,
    url text,
    at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    by_owner boolean NOT NULL,
    gate_overridden boolean NOT NULL DEFAULT false,
    PRIMARY KEY (project_id, number),
    CONSTRAINT project_outputs_fields CHECK (
        number > 0 AND octet_length(text) <= 4096
        AND (url IS NULL OR octet_length(url) BETWEEN 1 AND 2048)
    )
);
