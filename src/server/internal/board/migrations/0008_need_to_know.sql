-- Stage 2, part 9, sprint I: the need-to-know switch of each team. The project lead's team has no
-- row in teams, so the switch of every team lives here, keyed by the team's identifier, which is
-- its lead's. A team gets its row from the default of the service's settings when it is made: a
-- team lead's team when the project lead starts it, and the project lead's team when its first
-- worker starts or the owner sets its switch. A team without a row shows the default.
CREATE TABLE team_need_to_know (
    team_id text PRIMARY KEY,
    project_id text NOT NULL,
    need_to_know boolean NOT NULL
);
