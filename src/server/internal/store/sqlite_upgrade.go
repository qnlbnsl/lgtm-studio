package store

// sqliteMigrationSQL supports simple additions after the native baselines.
// A migration that changes constraints, data representations or triggers has
// a numbered SQLite file alongside its baseline. Leave unsupported statements
// intact so SQLite rejects them and the entire manifest rolls back.
func sqliteMigrationSQL(query string) string {
	tokens := sqliteTokens(query)
	for i, token := range tokens {
		switch token {
		case "create":
			// Ordinary SQLite tables allow null text primary keys. Keep
			// new tables as strict as the native baselines.
			if i+3 < len(tokens) && tokens[i+1] == "table" && tokens[i+3] == "(" {
				if n := sqliteEnd(tokens[i+3:]); n > 0 {
					tokens[i+3+n-1] = ") strict"
				}
			}
		case "boolean":
			// An integer alone would also accept 2 as a true flag.
			if i > 0 {
				tokens[i] = "int check (" + tokens[i-1] + " in (0,1))"
			}
		case "bigint", "smallint":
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
