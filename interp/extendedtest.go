package interp

// This file follows src/extendedtests.rs of brush-core: [[ ]], and the
// tests of one and two operands that [[ ]] and the builtin test share.

import (
	"errors"
	"io/fs"
	"strconv"
	"strings"

	"github.com/xo/hail/arith"
	"github.com/xo/hail/expand"
	"github.com/xo/hail/pattern"
	"github.com/xo/hail/syntax"
	"github.com/xo/hail/vfs"
)

// condStatus is a status that ends the evaluation of [[ ]] early, such as
// 2 for a regular expression that does not compile.
type condStatus struct {
	status int
}

// Error describes the status.
func (e *condStatus) Error() string {
	return "status " + strconv.Itoa(e.status)
}

// runExtendedTest runs [[ ]].
func (s *Shell) runExtendedTest(c *syntax.ExtendedTestExprCommand) error {
	loc, ok := c.Location()
	if ok {
		s.line = s.lineBase + loc.Start.Line
	}
	s.adjustLine()
	if err := s.runDebugTrap(s.commandText(loc, ok)); err != nil {
		if err == errSkip {
			return nil
		}
		return err
	}
	ok, err := s.evalExtended(c.Expr, false)
	var cs *condStatus
	switch {
	case errors.As(err, &cs):
		s.status = cs.status
	case err != nil:
		return err
	default:
		s.status = boolStatus(ok)
	}
	return s.errExit(true, false)
}

// condConfig returns the configuration of an expansion in [[ ]]. Patterns
// in [[ ]] read extglob always, as in bash.
func (s *Shell) condConfig() *expand.Config {
	cfg := s.expandConfig()
	cfg.ExtGlob = true
	cfg.Options.EnableExtendedGlobbing = true
	return cfg
}

// condWord expands an operand of [[ ]], with no field splitting and no
// filename expansion.
func (s *Shell) condWord(w syntax.Word) (string, error) {
	v, err := expand.Literal(s.condConfig(), w.Value)
	if err != nil {
		return "", s.expandFailed(err)
	}
	return v, nil
}

// condArithWord expands an operand of an arithmetic test of [[ ]], or of
// -v, whose subscripts expand once and are quoted, as in bash 5.3.
func (s *Shell) condArithWord(w syntax.Word) (string, error) {
	v, err := expand.ArithWord(s.condConfig(), w.Value)
	if err != nil {
		return "", s.expandFailed(err)
	}
	return v, nil
}

// evalExtended evaluates an expression of [[ ]]. invert is true under a !,
// for the trace of set -x.
func (s *Shell) evalExtended(e syntax.ExtendedTestExpr, invert bool) (bool, error) {
	switch e := e.(type) {
	case *syntax.ExtendedTestExprAnd:
		ok, err := s.evalExtended(e.Left, false)
		if err != nil || !ok {
			return false, err
		}
		return s.evalExtended(e.Right, false)
	case *syntax.ExtendedTestExprOr:
		ok, err := s.evalExtended(e.Left, false)
		if err != nil || ok {
			return ok, err
		}
		return s.evalExtended(e.Right, false)
	case *syntax.ExtendedTestExprNot:
		ok, err := s.evalExtended(e.Expr, !invert)
		return !ok, err
	case *syntax.ExtendedTestExprParenthesized:
		return s.evalExtended(e.Expr, invert)
	case *syntax.ExtendedTestExprUnaryTest:
		word := s.condWord
		if e.Predicate == syntax.UnaryPredicateShellVariableIsSetAndAssigned {
			word = s.condArithWord
		}
		operand, err := word(e.Operand)
		if err != nil {
			return false, err
		}
		s.traceCond(invert, unaryWord(e.Predicate), operand, "")
		if e.Predicate == syntax.UnaryPredicateShellVariableIsSetAndAssigned {
			// [[ -v ]] turns shopt array_expand_once off while it tests,
			// as bash 5.3 does.
			return s.varIsSetOnce(operand, false), nil
		}
		if _, ok := parseNumber(operand); !ok && e.Predicate == syntax.UnaryPredicateFdIsOpenTerminal {
			// bash checks that the operand of -t is a number.
			s.errorf("[[: %s: integer expected", operand)
			return false, &condStatus{status: 2}
		}
		return s.unaryTest(e.Predicate, operand), nil
	case *syntax.ExtendedTestExprBinaryTest:
		return s.evalExtendedBinary(e, invert)
	}
	return false, nil
}

// traceCond prints a test of [[ ]] for set -x, as bash does: the
// operands after their expansion, and two single quotes for an empty
// one.
func (s *Shell) traceCond(invert bool, op, left, right string) {
	if !s.opts.on("xtrace") {
		return
	}
	empty := func(v string) string {
		if v == "" {
			return "''"
		}
		return v
	}
	line := "[[ "
	if invert {
		line += "! "
	}
	if right == "" && op != "" && op[0] == '-' && len(op) == 2 {
		line += op + " " + empty(left)
	} else {
		line += empty(left) + " " + op + " " + empty(right)
	}
	s.traceLine(line + " ]]")
}

// binaryOpText returns the operator of a binary test as the script wrote
// it, such as "=" or "==", from the text between its operands.
func (s *Shell) binaryOpText(e *syntax.ExtendedTestExprBinaryTest) string {
	if e.Left.Loc != nil && e.Right.Loc != nil {
		start, end := e.Left.Loc.End.Offset, e.Right.Loc.Start.Offset
		if start <= end && end <= len(s.src) {
			if op := strings.TrimSpace(s.src[start:end]); op != "" {
				return op
			}
		}
	}
	return binaryWord(e.Predicate)
}

// evalExtendedBinary evaluates a test of [[ ]] with two operands.
func (s *Shell) evalExtendedBinary(e *syntax.ExtendedTestExprBinaryTest, invert bool) (bool, error) {
	word := s.condWord
	if isArithPredicate(e.Predicate) {
		word = s.condArithWord
	}
	left, err := word(e.Left)
	if err != nil {
		return false, err
	}
	op := s.binaryOpText(e)
	switch e.Predicate {
	case syntax.BinaryPredicateStringExactlyMatchesPattern, syntax.BinaryPredicateStringDoesNotExactlyMatchPattern:
		cfg := s.condConfig()
		pat, trace, err := expand.PatternTrace(cfg, e.Right.Value)
		if err != nil {
			return false, s.expandFailed(err)
		}
		s.traceCond(invert, op, left, trace)
		ok := pattern.Match(pat, left, cfg.MatchMode()|pattern.ExtGlob)
		return ok == (e.Predicate == syntax.BinaryPredicateStringExactlyMatchesPattern), nil
	case syntax.BinaryPredicateStringMatchesRegex, syntax.BinaryPredicateStringContainsSubstring:
		re, err := expand.Regex(s.condConfig(), e.Right.Value)
		if err != nil {
			return false, s.expandFailed(err)
		}
		s.traceCond(invert, "=~", left, re)
		return s.matchRegex(left, re)
	}
	if isArithPredicate(e.Predicate) {
		right, err := s.condArithWord(e.Right)
		if err != nil {
			return false, err
		}
		s.traceCond(invert, op, left, right)
		l, err := s.condArith(left)
		if err != nil {
			return false, err
		}
		r, err := s.condArith(right)
		if err != nil {
			return false, err
		}
		return compareInts(e.Predicate, l, r), nil
	}
	right, err := s.condWord(e.Right)
	if err != nil {
		return false, err
	}
	s.traceCond(invert, op, left, right)
	return s.binaryTest(e.Predicate, left, right), nil
}

// condArith evaluates an operand of an arithmetic test of [[ ]]. An error
// of arithmetic prints the message of bash, and ends the test with status
// 1.
func (s *Shell) condArith(text string) (int64, error) {
	v, ok, err := s.evalArith("[[", text, false)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, &condStatus{status: 1}
	}
	return v, nil
}

// matchRegex matches the text against the extended regular expression re,
// and sets BASH_REMATCH to the match and its groups. An expression that
// does not compile prints the message of bash, and ends the test with
// status 2. So does one that takes too many steps, with a message of hail.
func (s *Shell) matchRegex(text, re string) (bool, error) {
	r, err := compileRegex(re, s.opts.shopt["nocasematch"], s.utf8Locale())
	if err != nil {
		s.errorf("[[: invalid regular expression `%s': %s", re, err.Error())
		return false, &condStatus{status: 2}
	}
	m, err := r.Find(text)
	if err != nil {
		s.errorf("[[: `%s': %s", re, err)
		return false, &condStatus{status: 2}
	}
	var groups []string
	for i := 0; i+1 < len(m); i += 2 {
		if m[i] < 0 {
			groups = append(groups, "")
			continue
		}
		groups = append(groups, text[m[i]:m[i+1]])
	}
	s.setRematch(groups)
	return m != nil, nil
}

// setRematch sets the global array BASH_REMATCH to groups.
func (s *Shell) setRematch(groups []string) {
	v := s.vars.scopes[0].vars["BASH_REMATCH"]
	if v != nil && v.readonly {
		return
	}
	s.setSpecialArray("BASH_REMATCH", groups, true)
}

// isArithPredicate reports whether op compares two numbers.
func isArithPredicate(op syntax.BinaryPredicate) bool {
	switch op {
	case syntax.BinaryPredicateArithmeticEqualTo, syntax.BinaryPredicateArithmeticNotEqualTo,
		syntax.BinaryPredicateArithmeticLessThan, syntax.BinaryPredicateArithmeticLessThanOrEqualTo,
		syntax.BinaryPredicateArithmeticGreaterThan, syntax.BinaryPredicateArithmeticGreaterThanOrEqualTo:
		return true
	}
	return false
}

// compareInts applies an arithmetic predicate to l and r.
func compareInts(op syntax.BinaryPredicate, l, r int64) bool {
	switch op {
	case syntax.BinaryPredicateArithmeticEqualTo:
		return l == r
	case syntax.BinaryPredicateArithmeticNotEqualTo:
		return l != r
	case syntax.BinaryPredicateArithmeticLessThan:
		return l < r
	case syntax.BinaryPredicateArithmeticLessThanOrEqualTo:
		return l <= r
	case syntax.BinaryPredicateArithmeticGreaterThan:
		return l > r
	case syntax.BinaryPredicateArithmeticGreaterThanOrEqualTo:
		return l >= r
	}
	return false
}

// unaryWord returns the operator of a unary predicate, such as "-f".
func unaryWord(p syntax.UnaryPredicate) string {
	for _, u := range unaryOps {
		if u.pred == p {
			return u.word
		}
	}
	return ""
}

// binaryWord returns the operator of a binary predicate, such as "-nt".
func binaryWord(p syntax.BinaryPredicate) string {
	switch p {
	case syntax.BinaryPredicateStringExactlyMatchesPattern, syntax.BinaryPredicateStringExactlyMatchesString:
		return "=="
	case syntax.BinaryPredicateStringDoesNotExactlyMatchPattern, syntax.BinaryPredicateStringDoesNotExactlyMatchString:
		return "!="
	case syntax.BinaryPredicateStringMatchesRegex, syntax.BinaryPredicateStringContainsSubstring:
		return "=~"
	}
	for _, b := range binaryOps {
		if b.pred == p {
			return b.word
		}
	}
	return ""
}

// unaryOps are the unary operators of test and [[ ]], with the predicate
// of each one.
var unaryOps = []struct {
	word string
	pred syntax.UnaryPredicate
}{
	{"-a", syntax.UnaryPredicateFileExists},
	{"-b", syntax.UnaryPredicateFileExistsAndIsBlockSpecialFile},
	{"-c", syntax.UnaryPredicateFileExistsAndIsCharSpecialFile},
	{"-d", syntax.UnaryPredicateFileExistsAndIsDir},
	{"-e", syntax.UnaryPredicateFileExists},
	{"-f", syntax.UnaryPredicateFileExistsAndIsRegularFile},
	{"-g", syntax.UnaryPredicateFileExistsAndIsSetgid},
	{"-h", syntax.UnaryPredicateFileExistsAndIsSymlink},
	{"-k", syntax.UnaryPredicateFileExistsAndHasStickyBit},
	{"-n", syntax.UnaryPredicateStringHasNonZeroLength},
	{"-o", syntax.UnaryPredicateShellOptionEnabled},
	{"-p", syntax.UnaryPredicateFileExistsAndIsFifo},
	{"-r", syntax.UnaryPredicateFileExistsAndIsReadable},
	{"-s", syntax.UnaryPredicateFileExistsAndIsNotZeroLength},
	{"-t", syntax.UnaryPredicateFdIsOpenTerminal},
	{"-u", syntax.UnaryPredicateFileExistsAndIsSetuid},
	{"-v", syntax.UnaryPredicateShellVariableIsSetAndAssigned},
	{"-w", syntax.UnaryPredicateFileExistsAndIsWritable},
	{"-x", syntax.UnaryPredicateFileExistsAndIsExecutable},
	{"-z", syntax.UnaryPredicateStringHasZeroLength},
	{"-G", syntax.UnaryPredicateFileExistsAndOwnedByEffectiveGroupID},
	{"-L", syntax.UnaryPredicateFileExistsAndIsSymlink},
	{"-N", syntax.UnaryPredicateFileExistsAndModifiedSinceLastRead},
	{"-O", syntax.UnaryPredicateFileExistsAndOwnedByEffectiveUserID},
	{"-R", syntax.UnaryPredicateShellVariableIsSetAndNameRef},
	{"-S", syntax.UnaryPredicateFileExistsAndIsSocket},
}

// binaryOps are the binary operators of test that start with "-", with
// the predicate of each one.
var binaryOps = []struct {
	word string
	pred syntax.BinaryPredicate
}{
	{"-ef", syntax.BinaryPredicateFilesReferToSameDeviceAndInodeNumbers},
	{"-nt", syntax.BinaryPredicateLeftFileIsNewerOrExistsWhenRightDoesNot},
	{"-ot", syntax.BinaryPredicateLeftFileIsOlderOrDoesNotExistWhenRightDoes},
	{"-eq", syntax.BinaryPredicateArithmeticEqualTo},
	{"-ne", syntax.BinaryPredicateArithmeticNotEqualTo},
	{"-lt", syntax.BinaryPredicateArithmeticLessThan},
	{"-le", syntax.BinaryPredicateArithmeticLessThanOrEqualTo},
	{"-gt", syntax.BinaryPredicateArithmeticGreaterThan},
	{"-ge", syntax.BinaryPredicateArithmeticGreaterThanOrEqualTo},
}

// stat returns the information of the file at path, after symbolic links,
// or of the link itself with lstat.
func (s *Shell) stat(path string, lstat bool) (fs.FileInfo, error) {
	if path == "" {
		return nil, fs.ErrNotExist
	}
	if fd, ok := devFd(path); ok {
		if f := s.files.get(fd); f != nil && f.f != nil {
			return f.f.Stat()
		}
		if s.files.get(fd) == nil {
			return nil, errBadFd
		}
	}
	fsys, name, err := s.resolve(path)
	if err != nil {
		return nil, err
	}
	if lstat {
		return fs.Lstat(fsys, name)
	}
	return fs.Stat(fsys, name)
}

// access reports whether the user of hail has the permission mode on the
// file at path.
func (s *Shell) access(path string, mode vfs.AccessMode) bool {
	if path == "" {
		return false
	}
	if fd, ok := devFd(path); ok {
		f := s.files.get(fd)
		switch {
		case f == nil:
			return false
		case mode == vfs.AccessRead:
			return f.r != nil
		case mode == vfs.AccessWrite:
			return f.w != nil
		}
	}
	fsys, name, err := s.resolve(path)
	if err != nil {
		return false
	}
	if mode == vfs.AccessExec && s.fam.win {
		// A directory can be searched. A file runs by the rules of
		// Windows (windows.go).
		if info, err := fs.Stat(fsys, name); err != nil || !info.IsDir() {
			return err == nil && s.canExec(fsys, name)
		}
	}
	return vfs.Access(fsys, name, mode) == nil
}

// unaryTest applies a test of one operand.
func (s *Shell) unaryTest(op syntax.UnaryPredicate, operand string) bool {
	switch op {
	case syntax.UnaryPredicateStringHasNonZeroLength:
		return operand != ""
	case syntax.UnaryPredicateStringHasZeroLength:
		return operand == ""
	case syntax.UnaryPredicateShellOptionEnabled:
		return isSetOption(operand) && s.opts.on(operand)
	case syntax.UnaryPredicateShellVariableIsSetAndAssigned:
		return s.varIsSet(operand)
	case syntax.UnaryPredicateShellVariableIsSetAndNameRef:
		v := s.vars.lookupRaw(operand)
		return v != nil && v.nameref && v.set
	case syntax.UnaryPredicateFdIsOpenTerminal:
		n, ok := parseNumber(operand)
		if !ok || n < 0 || n > 1<<20 {
			return false
		}
		return s.isTerminalFile(s.files.get(int(n)))
	case syntax.UnaryPredicateFileExistsAndIsReadable:
		return s.access(operand, vfs.AccessRead)
	case syntax.UnaryPredicateFileExistsAndIsWritable:
		return s.access(operand, vfs.AccessWrite)
	case syntax.UnaryPredicateFileExistsAndIsExecutable:
		return s.access(operand, vfs.AccessExec)
	}
	lstat := op == syntax.UnaryPredicateFileExistsAndIsSymlink
	info, err := s.stat(operand, lstat)
	if err != nil {
		return false
	}
	mode := info.Mode()
	switch op {
	case syntax.UnaryPredicateFileExists:
		return true
	case syntax.UnaryPredicateFileExistsAndIsBlockSpecialFile:
		return mode&fs.ModeDevice != 0 && mode&fs.ModeCharDevice == 0
	case syntax.UnaryPredicateFileExistsAndIsCharSpecialFile:
		return mode&fs.ModeCharDevice != 0
	case syntax.UnaryPredicateFileExistsAndIsDir:
		return mode.IsDir()
	case syntax.UnaryPredicateFileExistsAndIsRegularFile:
		return mode.IsRegular()
	case syntax.UnaryPredicateFileExistsAndIsSetgid:
		return mode&fs.ModeSetgid != 0
	case syntax.UnaryPredicateFileExistsAndIsSetuid:
		return mode&fs.ModeSetuid != 0
	case syntax.UnaryPredicateFileExistsAndHasStickyBit:
		return mode&fs.ModeSticky != 0
	case syntax.UnaryPredicateFileExistsAndIsSymlink:
		return mode&fs.ModeSymlink != 0
	case syntax.UnaryPredicateFileExistsAndIsFifo:
		return mode&fs.ModeNamedPipe != 0
	case syntax.UnaryPredicateFileExistsAndIsSocket:
		return mode&fs.ModeSocket != 0
	case syntax.UnaryPredicateFileExistsAndIsNotZeroLength:
		return info.Size() > 0
	case syntax.UnaryPredicateFileExistsAndOwnedByEffectiveUserID:
		uid, _, ok := ownerOf(info)
		ids, known := s.ids()
		return ok && known && uid == ids.EUID
	case syntax.UnaryPredicateFileExistsAndOwnedByEffectiveGroupID:
		_, gid, ok := ownerOf(info)
		ids, known := s.ids()
		return ok && known && gid == ids.EGID
	case syntax.UnaryPredicateFileExistsAndModifiedSinceLastRead:
		atime, ok := fileAtime(info)
		return ok && atime.Before(info.ModTime())
	}
	return false
}

// binaryTest applies a test of two operands that are strings, files or
// numbers that are already numbers. The arithmetic tests of test read
// their operands themselves.
func (s *Shell) binaryTest(op syntax.BinaryPredicate, left, right string) bool {
	switch op {
	case syntax.BinaryPredicateStringExactlyMatchesString:
		return left == right
	case syntax.BinaryPredicateStringDoesNotExactlyMatchString:
		return left != right
	case syntax.BinaryPredicateLeftSortsBeforeRight:
		return left < right
	case syntax.BinaryPredicateLeftSortsAfterRight:
		return left > right
	case syntax.BinaryPredicateFilesReferToSameDeviceAndInodeNumbers:
		a, err1 := s.stat(left, false)
		b, err2 := s.stat(right, false)
		return err1 == nil && err2 == nil && sameFile(a, b)
	case syntax.BinaryPredicateLeftFileIsNewerOrExistsWhenRightDoesNot:
		a, err1 := s.stat(left, false)
		b, err2 := s.stat(right, false)
		switch {
		case err1 != nil:
			return false
		case err2 != nil:
			return true
		}
		return a.ModTime().After(b.ModTime())
	case syntax.BinaryPredicateLeftFileIsOlderOrDoesNotExistWhenRightDoes:
		a, err1 := s.stat(left, false)
		b, err2 := s.stat(right, false)
		switch {
		case err2 != nil:
			return false
		case err1 != nil:
			return true
		}
		return a.ModTime().Before(b.ModTime())
	}
	return false
}

// varIsSet reports whether the variable name is set, as test -v asks. name
// can name an element, as in a[1], or every element, as in a[@].
func (s *Shell) varIsSet(name string) bool {
	return s.varIsSetOnce(name, s.expandOnce())
}

// varIsSetOnce is varIsSet. With once, the subscript of an element does
// not expand, as with shopt array_expand_once on.
func (s *Shell) varIsSetOnce(name string, once bool) bool {
	base, index, sub := splitSubscript(name)
	if !sub {
		if n, err := strconv.Atoi(name); err == nil && n > 0 {
			return n <= len(s.params)
		}
		if !validName(name) {
			return false
		}
		if target, ok := s.vars.ref(name); !ok || strings.IndexByte(target, '[') >= 0 {
			// bash reads a reference to an element as the name of a
			// variable, which no variable has.
			return false
		}
		_, ok := s.Param(name)
		return ok
	}
	v := s.vars.lookup(base)
	if v == nil || !v.set {
		if (v == nil || v.kind != expand.Associative) && index != "@" && index != "*" {
			// bash evaluates the index even with no variable, and
			// reports its errors.
			if _, err := s.testIndex(index, once); err != nil {
				s.errorf("%s", err.Error())
			}
		}
		return false
	}
	if v.kind == expand.Associative {
		// bash 5.3 looks for the key @ or * of an associative array.
		key := index
		if !once {
			var err error
			if key, err = expand.Subscript(s.expandConfig(), index); err != nil {
				return false
			}
		}
		_, ok := v.Key(key)
		return ok
	}
	if index == "@" || index == "*" {
		return len(v.Keys()) > 0
	}
	i, err := s.testIndex(index, once)
	if err != nil {
		s.errorf("%s", err.Error())
		return false
	}
	_, ok, _ := v.Index(i)
	return ok
}

// testIndex evaluates the index of an element of an indexed array for -v.
// With once, it does not expand first, as with shopt array_expand_once on.
// [[ -v ]] quoted the index when it expanded it, and expand.Index removes
// those quotes, so that [[ -v a[b[1]] ]] reads b[1].
func (s *Shell) testIndex(index string, once bool) (int64, error) {
	if once {
		return arith.Eval(s, index)
	}
	return expand.Index(s.expandConfig(), index)
}

// ownerOf returns the owner and the group of the file of info: those that
// the system gives, or those that [vfs.StatOf] gives, as for a file in
// memory.
func ownerOf(info fs.FileInfo) (uid, gid int, ok bool) {
	if uid, gid, ok := fileOwner(info); ok {
		return uid, gid, true
	}
	if st, ok := vfs.StatOf(info); ok {
		return st.UID, st.GID, true
	}
	return 0, 0, false
}
