package errno

// hostTable returns the errors of the system.
func hostTable() []entry { return windowsTable() }
