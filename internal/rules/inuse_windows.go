package rules

// readOpenFiles is not needed: Windows itself refuses to delete open files.
func readOpenFiles() map[string]string { return map[string]string{} }
