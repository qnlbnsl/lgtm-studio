-- Issue 1904, first part: the wait notices. A lead hears of its workers that wait for an answer to
-- a request together, on a schedule. A row is a lead whose workers wait and that has been told of
-- them; told_at is the time of its latest notice. The row goes when no worker of the lead waits.
CREATE TABLE lead_wait_notices (
    lead_id text PRIMARY KEY REFERENCES agents (id) ON DELETE CASCADE,
    told_at timestamptz NOT NULL
);
