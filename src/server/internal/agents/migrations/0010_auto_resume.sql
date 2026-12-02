-- Stage 1, part 1: an agent that a restart of the machine or a new client program ended resumes by
-- itself. The mark says how: 'with_turn' opens the resumed start with the fixed message of a
-- restart, or with the original goal when the start never began; 'without_turn' resumes the saved
-- session of an idle agent and writes nothing. Only a failed agent carries the mark, and a resume
-- or a refused automatic resume clears it.
ALTER TABLE agents ADD COLUMN resume_mark text;
ALTER TABLE agents ADD CONSTRAINT agents_resume_mark CHECK (
    resume_mark IS NULL OR (state = 'failed' AND resume_mark IN ('with_turn', 'without_turn'))
);

-- A start that resumes a session without a turn becomes idle, not working, when it starts.
ALTER TABLE agents ADD COLUMN start_without_turn boolean NOT NULL DEFAULT false;
