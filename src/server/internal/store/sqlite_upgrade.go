package store

// sqliteMigrationSQL supports simple additions after the native baselines.
// A migration that changes constraints, data representations or triggers has
// a numbered SQLite file alongside its baseline. Leave unsupported statements
// intact so SQLite rejects them and the entire manifest rolls back.
func sqliteMigrationSQL(query string) string {
	tokens := sqliteTokens(query)
	for i, token := range tokens {
		switch token {
		case "bigint", "smallint", "boolean":
			tokens[i] = "int"
		case "bytea":
			tokens[i] = "blob"
		case "timestamptz", "uuid":
			tokens[i] = "text"
		case "current_timestamp":
			tokens[i] = "(lgtm_now())"
		}
	}
	return sqliteRender(tokens)
}
