package bc

import (
	"strconv"
)

// opcode is an operation of the machine. It takes its operands from the
// stack.
type opcode uint8

const (
	opHalt opcode = iota
	// opZero, opOne, opConst and opArray push a number: 0, 1, a constant of
	// the program, or the number of an array that is an argument.
	opZero
	opOne
	opConst
	opArray
	// opLoad and opStore read and write a simple variable, and the next two
	// add 1 to it or take 1 away, and leave the stack as it is. The number
	// of the variable is the argument.
	opLoad
	opStore
	opIncr
	opDecr
	// These do the same with the variables that change the work of bc, such
	// as scale.
	opLoadSpecial
	opStoreSpecial
	opIncrSpecial
	opDecrSpecial
	// These do the same with an element of an array, and take its index
	// from the stack.
	opLoadArray
	opStoreArray
	opIncrArray
	opDecrArray
	opDup
	opSwap
	opPop
	opAdd
	opSub
	opMul
	opDiv
	opMod
	opPow
	opNeg
	opNot
	opEqual
	opNotEqual
	opLess
	opLessEqual
	opMore
	opMoreEqual
	// opJump, opJumpZero and opJumpNotZero go on at a label.
	opJump
	opJumpZero
	opJumpNotZero
	// opWrite and opPrint write a number, with a newline or without one.
	// opText and opPrintText write a string, as it is or with its escapes.
	opWrite
	opPrint
	opText
	opPrintText
	opCall
	opReturn
	opLength
	opScaleOf
	opRoot
	opRead
	opRandom
)

// The numbers of the special variables. Other simple variables have the
// numbers from varFirst on.
const (
	varIbase = iota
	varObase
	varScale
	varHistory
	varLast
	varFirst
)

// instr is one operation of a program.
type instr struct {
	op opcode
	// arg is the argument: the number of a variable, a function, a
	// constant, a string or a label. When the code is complete, the
	// argument of a jump is the place in the code.
	arg int32
	// addr is the address after the operation in the code of GNU bc,
	// which a message of a runtime error names. GNU bc has one byte for an
	// operation, and more for its argument.
	addr int32
}

// literal is a number in the program, with the last value that the machine
// made of it and the base of
// that time.
type literal struct {
	text  string
	base  int
	value num
}

// call holds the kinds of the arguments of one call of a function.
type call struct {
	fn   int
	args []argument
}

// argument is the kind of an argument: a number or an array.
type argument bool

const (
	argNumber argument = false
	argArray  argument = true
)

// code is the code of a function, or of a block of statements outside of
// functions.
type code struct {
	ins      []instr
	literals []literal
	texts    []string
	calls    []call
	// labels holds the place in ins of each label.
	labels []int32
	addr   int32
}

// reset empties c and keeps its memory.
func (c *code) reset() {
	*c = code{ins: c.ins[:0], literals: c.literals[:0], texts: c.texts[:0], calls: c.calls[:0], labels: c.labels[:0]}
}

// emit adds an operation whose argument takes size bytes in GNU bc.
func (c *code) emit(op opcode, arg, size int) {
	c.addr += int32(1 + size)
	c.ins = append(c.ins, instr{op: op, arg: int32(arg), addr: c.addr})
}

// label returns a new label.
func (c *code) label() int {
	c.labels = append(c.labels, 0)
	return len(c.labels) - 1
}

// mark puts the label l at the end of the code.
func (c *code) mark(l int) {
	c.labels[l] = int32(len(c.ins))
}

// link ends the code, and gives each jump the place of its label.
func (c *code) link() {
	for i := range c.ins {
		switch in := &c.ins[i]; in.op {
		case opJump, opJumpZero, opJumpNotZero:
			in.arg = c.labels[in.arg]
		}
	}
}

// idSize returns the size in GNU bc of the number of a variable, an array
// or a function.
func idSize(id int) int {
	if id < 128 {
		return 1
	}
	return 2
}

// param is a parameter or an auto variable of a function.
type param struct {
	name string
	id   int
	// array is true for an array, and byName for an array that the
	// function changes for its caller.
	array, byName bool
}

// function is a function of the program, or one of the library of -l.
type function struct {
	name    string
	defined bool
	void    bool
	params  []param
	autos   []param
	code    code
	// builtin computes a function of the library. It is nil for one that
	// the program defined.
	builtin func(a *arith, args []num, scale int) (num, error)
}

// kind says what an expression is, for the statement that holds it and for
// the warnings of -w and -s.
type kind struct {
	// shown is true when bc prints the value of a statement of this kind.
	// An assignment is not shown.
	shown bool
	// compares is true when the expression holds a comparison.
	compares bool
	// wrapped is true for an expression between parentheses.
	wrapped bool
	// void is true for a call of a void function.
	void bool
	// given is false for an expression that a for statement leaves out.
	given bool
}

// join returns the kind of an operation on two expressions.
func join(a, b kind) kind {
	return kind{shown: a.shown || b.shown, compares: a.compares || b.compares}
}

// place is a variable, or an element of an array whose index is on the
// stack.
type place struct {
	id    int
	array bool
}

// loop holds the labels of a loop, for break and continue.
type loop struct {
	again, out int
	// cond and body are the labels of the parts of a for statement.
	cond, body int
	// breaks and continues are true from where a break and a continue
	// belong to the loop. After a fault before the body, GNU bc takes them
	// for statements of the loop outside.
	breaks, continues bool
}

// choice holds the labels of an if statement or of an operator && or ||.
type choice struct {
	other, end int
}

// The methods of the parser below emit the code of each construct. The
// rules in grammar.y call them.

// emit adds an operation with no argument in GNU bc. A function of the
// language, such as length, takes one byte more there.
func (p *parser) emit(op opcode, arg int) {
	size := 0
	switch op {
	case opArray:
		size = len(strconv.Itoa(arg)) + 1
	case opLength, opScaleOf, opRoot, opRead, opRandom:
		size = 1
	}
	p.code.emit(op, arg, size)
}

// jump adds a jump to the label l.
func (p *parser) jump(op opcode, l int) {
	p.code.emit(op, l, 2)
}

// mark puts the label l here.
func (p *parser) mark(l int) {
	p.code.mark(l)
}

// need reports an error when the expression of the kind k has no value.
func (p *parser) need(k kind, msg string) {
	if k.void {
		p.Error(msg)
	}
}

// need2 does the same for the two operands of an operator.
func (p *parser) need2(a, b kind, msg string) {
	p.need(kind{void: a.void || b.void}, msg)
}

// compared warns when an expression of the kind k holds a comparison.
func (p *parser) compared(k kind, msg string) {
	if k.compares {
		p.warn(msg)
	}
}

// constant pushes the number with the digits s.
func (p *parser) constant(s string) {
	for i := 0; i < len(s) && p.mode != modeExtended && !p.failed; i++ {
		// POSIX has no digit above F. After an error, GNU bc does not look
		// at the digits.
		if s[i] <= 'F' {
			continue
		}
		if p.mode == modeStandard {
			p.Error("Error in numeric constant")
			continue
		}
		p.warn("Non-standard base in numeric constant")
	}
	switch s {
	case "0":
		p.emit(opZero, 0)
	case "1":
		p.emit(opOne, 0)
	default:
		p.code.literals = append(p.code.literals, literal{text: s})
		p.code.emit(opConst, len(p.code.literals)-1, len(s)+1)
	}
}

// text writes the string s.
func (p *parser) text(op opcode, s string) {
	p.code.texts = append(p.code.texts, s)
	p.code.emit(op, len(p.code.texts)-1, len(s)+1)
}

// access adds the operation of the family op, which starts at opLoad, on
// the variable v.
func (p *parser) access(op opcode, v place) {
	switch {
	case v.array:
		op += opLoadArray - opLoad
	case v.id < varFirst:
		op += opLoadSpecial - opLoad
	}
	p.code.emit(op, v.id, idSize(v.id))
}

// load pushes the value of v.
func (p *parser) load(v place) {
	p.access(opLoad, v)
}

// step adds 1 to v or takes 1 away, and pushes the value from before or
// after.
func (p *parser) step(v place, by int, before bool) {
	op := opIncr
	if by < 0 {
		op = opDecr
	}
	if v.array {
		p.emit(opDup, 0)
	}
	if before {
		p.access(op, v)
		p.access(opLoad, v)
		return
	}
	p.access(opLoad, v)
	if v.array {
		p.emit(opSwap, 0)
	}
	p.access(op, v)
}

// startAssign prepares an assignment to v. op is opHalt for "=", and the
// operation of an operator such as "+=" otherwise.
func (p *parser) startAssign(v place, op int) {
	if opcode(op) == opHalt {
		return
	}
	if v.array {
		p.emit(opDup, 0)
	}
	p.load(v)
}

// endAssign ends the assignment that startAssign prepared.
func (p *parser) endAssign(v place, op int) {
	if opcode(op) != opHalt {
		p.emit(opcode(op), 0)
	}
	p.access(opStore, v)
}

// binary adds an operation on two numbers and returns the kind of its
// result.
func (p *parser) binary(op opcode, a, b kind) kind {
	p.need2(a, b, "void expression with "+string("+-*/%^"[op-opAdd]))
	p.emit(op, 0)
	return join(a, b)
}

// push keeps the labels of a construct until pop takes them.
func (p *parser) push(c choice) {
	p.choices = append(p.choices, c)
}

func (p *parser) pop() choice {
	c := p.choices[len(p.choices)-1]
	p.choices = p.choices[:len(p.choices)-1]
	return c
}

// startAnd comes after the first operand of &&, and endAnd after the
// second. The result is the first operand when that is 0.
func (p *parser) startAnd() {
	c := choice{end: p.code.label()}
	p.emit(opDup, 0)
	p.jump(opJumpZero, c.end)
	p.emit(opPop, 0)
	p.push(c)
}

func (p *parser) endAnd() {
	c := p.pop()
	p.emit(opDup, 0)
	p.jump(opJumpZero, c.end)
	p.emit(opPop, 0)
	p.emit(opOne, 0)
	p.mark(c.end)
}

// startOr and endOr do the same for ||.
func (p *parser) startOr() {
	c := choice{other: p.code.label(), end: p.code.label()}
	p.jump(opJumpNotZero, c.other)
	p.push(c)
}

func (p *parser) endOr() {
	c := p.pop()
	p.jump(opJumpNotZero, c.other)
	p.emit(opZero, 0)
	p.jump(opJump, c.end)
	p.mark(c.other)
	p.emit(opOne, 0)
	p.mark(c.end)
}

// startIf comes after the condition of an if statement.
func (p *parser) startIf() {
	c := choice{other: p.code.label()}
	c.end = c.other
	p.jump(opJumpZero, c.other)
	p.push(c)
}

func (p *parser) startElse() {
	c := p.pop()
	c.end = p.code.label()
	p.jump(opJump, c.end)
	p.mark(c.other)
	p.push(c)
}

func (p *parser) endIf() {
	p.mark(p.pop().end)
}

// startLoop makes the labels of a loop.
func (p *parser) startLoop() {
	p.loops = append(p.loops, loop{again: p.code.label(), out: p.code.label(), cond: p.code.label(), body: p.code.label()})
}

// loop returns the innermost loop.
func (p *parser) loop() loop {
	return p.loops[len(p.loops)-1]
}

// forPart adds the code after the expression i of a for statement: the
// start, the condition or the step.
func (p *parser) forPart(k kind, i int) {
	l := p.loop()
	name := [...]string{"first", "second", "third"}[i]
	p.need(k, name+" expression is void")
	if i != 1 {
		p.compared(k, "Comparison in "+name+" for expression")
		if k.given {
			p.emit(opPop, 0)
		}
	}
	switch i {
	case 0:
		p.mark(l.cond)
	case 1:
		if !k.given {
			p.emit(opOne, 0)
		}
		p.jump(opJumpNotZero, l.body)
		p.jump(opJump, l.out)
		p.mark(l.again)
		p.open(true, true)
	case 2:
		p.jump(opJump, l.cond)
		p.mark(l.body)
	}
}

// noExpression reports an expression that a for statement leaves out.
func (p *parser) noExpression() {
	p.warn("Missing expression in for statement")
}

// open says whether a break and a continue belong to the innermost loop
// from here on.
func (p *parser) open(breaks, continues bool) {
	l := &p.loops[len(p.loops)-1]
	l.breaks, l.continues = breaks, continues
}

// endLoop ends the innermost loop.
func (p *parser) endLoop() {
	l := p.loop()
	p.jump(opJump, l.again)
	p.mark(l.out)
	p.loops = p.loops[:len(p.loops)-1]
}

// leave adds a break statement, or a continue statement when again is
// true.
func (p *parser) leave(again bool) {
	if again {
		p.warn("Continue statement")
	}
	i := len(p.loops) - 1
	for i >= 0 && !(again && p.loops[i].continues || !again && p.loops[i].breaks) {
		i--
	}
	switch {
	case i < 0 && again:
		p.Error("Continue outside a for")
	case i < 0:
		p.Error("Break outside a for/while")
	case again:
		p.jump(opJump, p.loops[i].again)
	default:
		p.jump(opJump, p.loops[i].out)
	}
}

// show ends a statement that is an expression.
func (p *parser) show(k kind) {
	p.compared(k, "comparison in expression")
	if k.void || !k.shown {
		p.emit(opPop, 0)
		return
	}
	p.emit(opWrite, 0)
}

// result checks the expression of a return statement.
func (p *parser) result(k kind) {
	p.compared(k, "comparison in return expression")
	if !k.wrapped {
		p.warn("return expression requires parenthesis")
	}
	p.need(k, "return requires non-void expression")
	if p.fn != nil && p.fn.void {
		p.Error("Return expression in a void function.")
	}
}

// giveBack ends a return statement.
func (p *parser) giveBack() {
	if p.fn == nil {
		p.Error("Return outside of a function.")
	}
	p.emit(opReturn, 0)
}

// startCall starts the arguments of a call, and addArg adds one of the
// kind a.
func (p *parser) startCall() {
	p.calls = append(p.calls, nil)
}

func (p *parser) addArg(a argument) {
	i := len(p.calls) - 1
	p.calls[i] = append(p.calls[i], a)
}

// endCall ends the call of the function name, and reports whether that
// function is void.
func (p *parser) endCall(name string) bool {
	i := len(p.calls) - 1
	args := p.calls[i]
	p.calls = p.calls[:i]
	id := p.functionID(name)
	p.code.calls = append(p.code.calls, call{fn: id, args: args})
	// The address is the one before the kinds of the arguments, because
	// GNU bc finds there that a function is not defined.
	p.code.emit(opCall, len(p.code.calls)-1, idSize(id))
	p.code.addr += int32(len(args)) + 1
	return p.m.funcs[id].void
}

// param returns the parameter or the auto variable name.
func (p *parser) param(name string, array, byName bool) param {
	v := param{name: name, array: array, byName: byName}
	if array {
		v.id = p.arrayID(name)
	} else {
		v.id = p.variableID(name)
	}
	if byName {
		p.warn("Call by variable arrays")
	}
	return v
}

// startFunction starts the definition of the function name. Until its end,
// no function of that name is defined.
func (p *parser) startFunction(name string, void bool) {
	id := p.functionID(name)
	p.fn = &function{name: name, void: void}
	p.m.funcs[id] = p.fn
	p.main, p.code = p.code, &p.fn.code
}

// declare checks and keeps the parameters and the auto variables.
func (p *parser) declare(params, autos []param) {
	same := func(a, b param) bool {
		return a.id == b.id && a.array == b.array
	}
	for i, v := range params {
		for _, w := range params[:i] {
			if same(v, w) {
				p.Error("duplicate parameter names")
				break
			}
		}
	}
	for _, v := range params {
		if v.byName {
			p.warn("Variable array parameter")
		}
	}
	for i, v := range autos {
		for _, w := range autos[:i] {
			if same(v, w) {
				p.Error("duplicate auto variable names")
				break
			}
		}
		for _, w := range params {
			if same(v, w) {
				p.Error("variable in both parameter and auto lists")
			}
		}
		if v.byName {
			p.Error("* not allowed here")
		}
	}
	p.fn.params, p.fn.autos = params, autos
}

// endFunction ends the definition of a function. A function with an error
// stays undefined.
func (p *parser) endFunction() {
	p.emit(opZero, 0)
	p.emit(opReturn, 0)
	p.code.link()
	p.fn.defined = !p.failed
	p.code, p.main, p.fn = p.main, nil, nil
}
