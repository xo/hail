package interp

// This file follows the export of functions of src/env.rs of brush-core:
// export -f puts a function in the environment of a child, as the variable
// BASH_FUNC_name%%, and a shell that starts takes the functions of its
// environment, as bash does.

import (
	"slices"
	"strings"

	"github.com/xo/hail/syntax"
)

// funcEnvPrefix and funcEnvSuffix frame the name of an exported function
// in the name of its variable of the environment.
const (
	funcEnvPrefix = "BASH_FUNC_"
	funcEnvSuffix = "%%"
)

// environ returns the environment of a child: the exported variables and
// the exported functions, sorted.
func (s *Shell) environ() []string {
	env := append(s.vars.environ(), s.fam.passEnv...)
	for _, name := range s.funcNames() {
		if fn := s.funcs[name]; fn.exported {
			env = append(env, funcEnvPrefix+name+funcEnvSuffix+"="+funcEnvValue(fn))
		}
	}
	slices.Sort(env)
	return env
}

// funcEnvValue returns the value of the variable of the environment of an
// exported function, as bash writes it: () and the body, with each line
// after the first one indented by one space.
func funcEnvValue(fn *function) string {
	lines := strings.Split(fn.def.String(), "\n")
	if len(lines) < 2 {
		return "() " + fn.def.Body.String()
	}
	var b strings.Builder
	b.WriteString("() ")
	for i, line := range lines[1:] {
		trimmed := strings.TrimLeft(line, " \t")
		switch {
		case i == 0:
			b.WriteString(strings.TrimRight(line, " ") + " ")
		case i == 1:
			b.WriteString(" " + trimmed)
		case trimmed == "}" && i == len(lines)-2:
			b.WriteString("\n}")
		default:
			b.WriteString("\n " + trimmed)
		}
	}
	return b.String()
}

// importFunc defines the function of the variable of the environment
// name=value, when name is BASH_FUNC_f%% and value is the body of a
// function. It reports whether it took the variable.
func (s *Shell) importFunc(name, value string) bool {
	fname, ok := strings.CutPrefix(name, funcEnvPrefix)
	if !ok {
		return false
	}
	fname, ok = strings.CutSuffix(fname, funcEnvSuffix)
	if !ok || fname == "" || !strings.HasPrefix(value, "() {") {
		return false
	}
	src := fname + " " + value
	prog, err := syntax.NewParser(strings.NewReader(src), s.parserOptions()).ParseProgram()
	if err != nil || len(prog.CompleteCommands) != 1 {
		return true
	}
	items := prog.CompleteCommands[0].Items
	if len(items) != 1 || len(items[0].AndOrList.Additional) > 0 || len(items[0].AndOrList.First.Seq) != 1 {
		return true
	}
	def, ok := items[0].AndOrList.First.Seq[0].(*syntax.CommandFunction)
	if !ok || def.Definition.Name.Value != fname {
		return true
	}
	s.funcs[fname] = &function{def: &def.Definition, src: src, exported: true}
	return true
}
