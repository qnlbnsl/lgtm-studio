-- The removal of a repository, issue 1537. A removed repository whose archived or deleted projects
-- still name it stays as a row that no list shows, so that those projects stay readable. A removed
-- repository that no project names is deleted. A removed row is never tracked or set up again: the
-- same link is stored as a new repository.
ALTER TABLE repositories ADD COLUMN removed boolean NOT NULL DEFAULT false;
