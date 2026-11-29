package expand

// This file follows the tilde expansion of src/expansion.rs of brush-core.

import "github.com/xo/hail/syntax"

// DirStack is an [Env] that holds a directory stack, as pushd builds it.
// Without it, the stack holds the working directory alone.
type DirStack interface {
	// StackDir returns the directory n of the stack, counted from the top,
	// or from the bottom with fromBottom. The top is the working
	// directory. The bool is false when the stack has no such entry.
	StackDir(n int, fromBottom bool) (string, bool)
}

// tilde expands a tilde expression. raw is its text, which stays as it is
// when the expression names nothing, as for ~nosuchuser or ~- with OLDPWD
// not set.
//
// ~N, ~+N and ~-N read the directory stack of an Env that is a
// [DirStack]. For any other Env, the stack holds the working directory
// alone, so ~0, ~+0 and ~-0 give $PWD.
func (x *expander) tilde(expr syntax.TildeExpr, raw string) string {
	env := x.cfg.Env
	switch e := expr.(type) {
	case *syntax.TildeExprHome:
		if v, ok := env.Home(""); ok {
			return v
		}
	case *syntax.TildeExprUserHome:
		if v, ok := env.Home(e.User); ok {
			return v
		}
	case *syntax.TildeExprWorkingDir:
		if v, ok := env.Param("PWD"); ok {
			return v
		}
	case *syntax.TildeExprOldWorkingDir:
		if v, ok := env.Param("OLDPWD"); ok {
			return v
		}
	case *syntax.TildeExprNthDirFromTopOfDirStack:
		if v, ok := stackDir(env, e.N, false); ok {
			return v
		}
	case *syntax.TildeExprNthDirFromBottomOfDirStack:
		if v, ok := stackDir(env, e.N, true); ok {
			return v
		}
	}
	return raw
}

// stackDir returns the directory n of the directory stack of env.
func stackDir(env Env, n int, fromBottom bool) (string, bool) {
	if ds, ok := env.(DirStack); ok {
		return ds.StackDir(n, fromBottom)
	}
	if n == 0 {
		return env.Param("PWD")
	}
	return "", false
}
