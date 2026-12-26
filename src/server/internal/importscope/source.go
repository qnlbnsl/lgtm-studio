package importscope

// SourceCommit is the SQL expression of the commit whose sources an import covers, over the
// projects table named p: the last commit of the base branch that Studio compared, or the commit at
// which the import started.
const SourceCommit = "coalesce(nullif(p.import_checked_commit,''),p.import_start_commit,'')"
