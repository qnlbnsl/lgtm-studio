CREATE TABLE model_team_profiles (
    harness text NOT NULL,
    model_id text NOT NULL,
    profile bytea NOT NULL,
    PRIMARY KEY (harness, model_id)
);
