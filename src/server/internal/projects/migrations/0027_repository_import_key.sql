-- PostgreSQL already requires this primary key. Earlier local databases
-- allowed a missing key on a repository import. Preserve every existing row.
ALTER TABLE repository_imports ALTER COLUMN repository_id SET NOT NULL;
