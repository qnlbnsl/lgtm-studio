-- Stage 1, part 3, sprint B: the teams of a project. Each lead has a team. The project lead's team
-- is named after the project and holds every sprint of the project that no other team holds, so it
-- needs no row. A team lead's team has a row here, with the team lead's identifier as its own.
--
-- The parts migrate in the order of their names, so this table names the records of the Projects
-- and Agents parts by identifier only, without a foreign key.
CREATE TABLE teams (
    -- The identifier of the team lead, which is also the team's identifier.
    id text PRIMARY KEY,
    project_id text NOT NULL,
    -- The team's number within its project: 1 for "Team 1".
    number integer NOT NULL,
    name text NOT NULL,
    -- The sprints of the team, in the order they joined it.
    sprint_ids text[] NOT NULL,
    -- True when the owner deleted the team. Its sprints return to the project lead's team.
    deleted boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    CONSTRAINT teams_number UNIQUE (project_id, number),
    CONSTRAINT teams_fields CHECK (
        number > 0 AND octet_length(name) BETWEEN 1 AND 128 AND cardinality(sprint_ids) <= 128
    )
);

CREATE INDEX teams_project ON teams (project_id, created_at, id);

-- A project has one channel of its leads.
CREATE UNIQUE INDEX channels_leads ON channels (project_id) WHERE kind = 3;
