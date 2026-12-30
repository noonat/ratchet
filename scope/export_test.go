package scope

// Parse is parse, for the tests of what one file's content gives.
var Parse = parse

// OpenRegular is openRegular, which a named pipe must not block.
var OpenRegular = openRegular

// WalkRemoved searches a scope's folder that is not there, as when it was
// removed after its links were resolved.
func WalkRemoved(folder string) error {
	return (&search{listing: &Listing{}}).walk(folder, "", true)
}

// KeyTables returns the keys that the parser allows in each object, by the
// object's name, "" for the file's own.
func KeyTables() map[string][]string {
	return map[string][]string{
		"":           keys(fileFields),
		"workspace":  keys(workspaceFields),
		"run":        keys(runFields),
		"repository": keys(repositoryFields),
		"defaults":   keys(defaultsFields),
	}
}
