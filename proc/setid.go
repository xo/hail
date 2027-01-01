package proc

import "errors"

// errKeptIDs is the error of a process that still has another effective ID
// after DropIDs.
var errKeptIDs = errors.New("the effective IDs did not change")
