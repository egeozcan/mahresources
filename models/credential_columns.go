package models

import "strings"

// credentialColumns are the columns that hold a bearer credential inside a
// table whose other columns are ordinary content. Every query surface that
// lets a caller name columns consults this one list:
//
//   - saved SQL: the SQLite authorizer reads such a column as NULL and the
//     bytecode check refuses any read of it that slips past the authorizer
//     (saved_sql_driver.go, saved_sql_bytecode.go); the PostgreSQL read-only
//     role is granted every column of the table except these, and refused when
//     it can read one (saved_sql_postgres_role.go);
//   - list sorting: ValidateSortColumn refuses them as sort keys.
//
// MRQL never names a column a caller chooses; its one field over such a
// column, the note-only `shared`, is a presence test (mrql/translator.go).
//
// notes.share_token is the share server's bearer credential (#153, #165). A
// table that is wholly secret belongs in savedSQLTables as false instead.
var credentialColumns = map[string][]string{
	"notes": {"share_token"},
}

// IsCredentialColumn reports whether table.column holds a bearer credential.
func IsCredentialColumn(table, column string) bool {
	for _, c := range credentialColumns[strings.ToLower(table)] {
		if strings.EqualFold(c, column) {
			return true
		}
	}
	return false
}

// IsCredentialColumnName reports whether column is a credential column of any
// table, for a caller that does not know which table a bare name belongs to.
func IsCredentialColumnName(column string) bool {
	for _, cols := range credentialColumns {
		for _, c := range cols {
			if strings.EqualFold(c, column) {
				return true
			}
		}
	}
	return false
}

// CredentialColumns returns a copy of the credential column list, by table.
func CredentialColumns() map[string][]string {
	out := make(map[string][]string, len(credentialColumns))
	for table, cols := range credentialColumns {
		out[table] = append([]string(nil), cols...)
	}
	return out
}
