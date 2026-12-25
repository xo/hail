package bc

import (
	"fmt"
	"math/rand/v2"
)

// maxIndex is the largest index of an array, as in GNU bc.
const maxIndex = 1<<24 - 1

// maxDepth is the number of calls of functions that can be open. It keeps
// a recursion with no end from taking all the memory. GNU bc has no such
// limit.
const maxDepth = 500000

// The faults of the machine.
const (
	errDepth = fault("function calls nested too deeply")
	errCount = fault("Parameter number mismatch")
	errInput = fault("end of input in read()")
)

// page holds a part of the elements of an array.
type page [256]num

// array is an array of bc. An element that was never set is 0.
type array struct {
	pages []*page
}

// get returns the element i.
func (a *array) get(i int) num {
	if a == nil || i>>8 >= len(a.pages) || a.pages[i>>8] == nil {
		return num{}
	}
	return a.pages[i>>8][i&255]
}

// set changes the element i.
func (a *array) set(i int, v num) {
	if n := i >> 8; n >= len(a.pages) {
		a.pages = append(a.pages, make([]*page, n+1-len(a.pages))...)
	}
	if a.pages[i>>8] == nil {
		a.pages[i>>8] = new(page)
	}
	a.pages[i>>8][i&255] = v
}

// clone returns a copy of a.
func (a *array) clone() *array {
	c := new(array)
	if a == nil {
		return c
	}
	c.pages = make([]*page, len(a.pages))
	for i, p := range a.pages {
		if p != nil {
			q := *p
			c.pages[i] = &q
		}
	}
	return c
}

// saved is the value that a parameter or an auto variable had before a
// call.
type saved struct {
	param param
	value num
	array *array
}

// frame is an open call: where its caller goes on, and what the caller has
// to get back.
type frame struct {
	fn   *function
	code *code
	pc   int
	base int
	// saves is the length of the list of saved values before the call.
	saves int
}

// machine runs the code of bc.
type machine struct {
	arith
	out *writer
	in  *input

	vars       []num
	arrays     []*array
	arrayNames []string
	funcs      []*function

	scale, ibase, obase, history int
	last                         num
	// mode decides about an ibase above 16, and about the length of the
	// line of a string.
	mode mode

	stack  []num
	saves  []saved
	frames []frame

	// random gives the numbers of random(). seed gives it a start.
	random *rand.Rand
	seed   func() uint64
}

// newMachine returns a machine with the values that bc starts with.
func newMachine(out *writer, in *input, stop func() bool) *machine {
	return &machine{
		arith: arith{stop: stop}, out: out, in: in,
		ibase: 10, obase: 10, history: -1,
		vars: make([]num, varFirst), arrays: make([]*array, 1), arrayNames: make([]string, 1), funcs: make([]*function, 1),
	}
}

// message writes a message to the standard error, after what the program
// wrote before it.
func (m *machine) message(s string) {
	m.out.message(s)
}

// where says which function runs, for a message.
func (m *machine) where(addr int32) string {
	name := "(main)"
	if n := len(m.frames); n > 0 {
		name = m.frames[n-1].fn.name
	}
	return fmt.Sprintf("(func=%s, adr=%d)", name, addr)
}

// warn writes a warning, after which the program goes on.
func (m *machine) warn(addr int32, format string, args ...any) {
	m.message(fmt.Sprintf("Runtime warning %s: %s\n", m.where(addr), fmt.Sprintf(format, args...)))
}

// run runs the code c, which is outside of functions. It returns true when
// the program ends with it. An error ends only this code, and gives each
// variable of an open call its value from before.
func (m *machine) run(c *code) bool {
	addr, halt, err := m.exec(c)
	if m.stop() {
		return true
	}
	if err != nil {
		m.message(fmt.Sprintf("Runtime error %s: %s\n", m.where(addr), err))
	}
	m.restore(0)
	clear(m.stack[:cap(m.stack)])
	m.stack, m.frames = m.stack[:0], m.frames[:0]
	return halt
}

// restore gives back the saved values from the place n on.
func (m *machine) restore(n int) {
	for i := len(m.saves) - 1; i >= n; i-- {
		s := &m.saves[i]
		if s.param.array {
			m.arrays[s.param.id] = s.array
		} else {
			m.vars[s.param.id] = s.value
		}
		*s = saved{}
	}
	m.saves = m.saves[:n]
}

// save keeps the value of the variable v until the end of the call.
func (m *machine) save(v param) {
	s := saved{param: v}
	if v.array {
		s.array = m.arrays[v.id]
	} else {
		s.value = m.vars[v.id]
	}
	m.saves = append(m.saves, s)
}

// checkEvery is the number of operations between two questions whether the
// applet must stop.
const checkEvery = 4096

// exec runs the code c until it ends, halts or fails. It returns the
// address of a failure.
func (m *machine) exec(c *code) (int32, bool, error) {
	pc, base := 0, -1
	stack := m.stack[:0]
	defer func() { m.stack = stack[:0] }()
	for count := checkEvery; ; count-- {
		if count == 0 {
			if m.stop() {
				return 0, true, nil
			}
			count = checkEvery
		}
		if pc >= len(c.ins) {
			return 0, false, nil
		}
		in := &c.ins[pc]
		pc++
		n := len(stack)
		var err error
		switch in.op {
		case opHalt:
			return 0, true, nil
		case opZero:
			stack = append(stack, num{})
		case opOne:
			stack = append(stack, num{small: 1})
		case opConst:
			b := base
			if b < 0 {
				b = m.ibase
			}
			l := &c.literals[in.arg]
			if l.base != b {
				if l.value, err = m.parse(l.text, b); err != nil {
					break
				}
				if l.value.big != nil && m.stop() {
					return 0, true, nil
				}
				l.base = b
			}
			stack = append(stack, l.value)
		case opArray:
			stack = append(stack, num{small: int64(in.arg)})
		case opLoad:
			stack = append(stack, m.vars[in.arg])
		case opStore:
			m.vars[in.arg] = stack[n-1]
		case opIncr, opDecr:
			by := int64(1)
			if in.op == opDecr {
				by = -1
			}
			v := &m.vars[in.arg]
			if v.big == nil && v.scale == 0 && v.small < maxSmall && v.small > -maxSmall {
				v.small += by
				break
			}
			var r num
			if r, err = m.add(*v, num{small: by}); err == nil {
				*v = r
			}
		case opLoadSpecial:
			stack = append(stack, m.special(in.arg))
		case opStoreSpecial:
			m.setSpecial(in.arg, stack[n-1], in.addr)
		case opIncrSpecial, opDecrSpecial:
			err = m.stepSpecial(in.arg, in.op == opIncrSpecial, in.addr)
		case opLoadArray:
			var i int
			if i, err = m.index(in.arg, stack[n-1]); err == nil {
				stack[n-1] = m.arrays[in.arg].get(i)
			}
		case opStoreArray:
			var i int
			if i, err = m.index(in.arg, stack[n-2]); err == nil {
				v := stack[n-1]
				m.element(in.arg).set(i, v)
				stack[n-2] = v
				stack = stack[:n-1]
			}
		case opIncrArray, opDecrArray:
			by := num{small: 1}
			if in.op == opDecrArray {
				by.small = -1
			}
			var i int
			if i, err = m.index(in.arg, stack[n-1]); err != nil {
				break
			}
			a := m.element(in.arg)
			var r num
			if r, err = m.add(a.get(i), by); err == nil {
				a.set(i, r)
				stack = stack[:n-1]
			}
		case opDup:
			stack = append(stack, stack[n-1])
		case opSwap:
			stack[n-1], stack[n-2] = stack[n-2], stack[n-1]
		case opPop:
			stack = stack[:n-1]
		case opAdd, opSub, opMul, opDiv, opMod, opPow:
			x, y := stack[n-2], stack[n-1]
			var r num
			switch in.op {
			case opAdd:
				r, err = m.add(x, y)
			case opSub:
				r, err = m.add(x, y.neg())
			case opMul:
				r, err = m.mul(x, y, m.scale)
			case opDiv:
				r, err = m.div(x, y, m.scale)
			case opMod:
				r, err = m.mod(x, y, m.scale)
			case opPow:
				if y.scale > 0 {
					m.warn(in.addr, "non-zero scale in exponent")
					if y, err = m.cut(y, 0); err != nil {
						break
					}
				}
				r, err = m.raise(x, y, m.scale)
			}
			stack[n-2] = r
			stack = stack[:n-1]
			if (x.big != nil || y.big != nil || r.big != nil) && m.stop() {
				return 0, true, nil
			}
		case opNeg:
			stack[n-1] = stack[n-1].neg()
		case opNot:
			stack[n-1] = boolNum(stack[n-1].sign() == 0)
		case opEqual, opNotEqual, opLess, opLessEqual, opMore, opMoreEqual:
			var d int
			if d, err = m.cmp(stack[n-2], stack[n-1]); err != nil {
				break
			}
			var r bool
			switch in.op {
			case opEqual:
				r = d == 0
			case opNotEqual:
				r = d != 0
			case opLess:
				r = d < 0
			case opLessEqual:
				r = d <= 0
			case opMore:
				r = d > 0
			case opMoreEqual:
				r = d >= 0
			}
			stack[n-2] = boolNum(r)
			stack = stack[:n-1]
		case opJump:
			pc = int(in.arg)
		case opJumpZero, opJumpNotZero:
			if (stack[n-1].sign() == 0) == (in.op == opJumpZero) {
				pc = int(in.arg)
			}
			stack = stack[:n-1]
		case opWrite, opPrint:
			if err = m.write(stack[n-1], in.op == opWrite); err == nil {
				m.last = stack[n-1]
				stack = stack[:n-1]
			}
			if m.stop() {
				return 0, true, nil
			}
		case opText:
			if s := c.texts[in.arg]; m.mode == modeStandard {
				// With -s a string does not count for the length of a line.
				m.out.put([]byte(s))
			} else {
				m.out.text(s)
			}
		case opPrintText:
			m.out.escaped(c.texts[in.arg])
		case opCall:
			k := &c.calls[in.arg]
			f := m.funcs[k.fn]
			if !f.defined {
				return in.addr, false, fault("Function " + f.name + " not defined.")
			}
			at := in.addr + int32(min(len(k.args), len(f.params))) + 1
			if len(k.args) != len(f.params) {
				return at, false, errCount
			}
			if f.builtin != nil {
				var r num
				first := n - len(k.args)
				for i, a := range k.args {
					if a == argArray {
						return in.addr + int32(len(k.args)-i), false, fault("Parameter type mismatch, parameter " + f.params[i].name + ".")
					}
				}
				r, err = f.builtin(&m.arith, stack[first:], m.scale)
				if m.stop() {
					return 0, true, nil
				}
				if err == nil {
					stack = append(stack[:first], r)
				}
				break
			}
			if len(m.frames) >= maxDepth {
				return at, false, errDepth
			}
			saves := len(m.saves)
			for i := len(f.params) - 1; i >= 0; i-- {
				// The last parameter gets its value first, and an array
				// that is an argument can be such a parameter, as in GNU bc.
				v, a := f.params[i], k.args[i]
				if v.array != bool(a) {
					return in.addr + int32(len(f.params)-i), false, fault("Parameter type mismatch, parameter " + v.name + ".")
				}
				n--
				m.save(v)
				switch {
				case !v.array:
					m.vars[v.id] = stack[n]
				case v.byName:
					m.arrays[v.id] = m.element(int32(stack[n].small))
				default:
					m.arrays[v.id] = m.arrays[stack[n].small].clone()
				}
			}
			for _, v := range f.autos {
				m.save(v)
				if v.array {
					m.arrays[v.id] = nil
				} else {
					m.vars[v.id] = num{}
				}
			}
			stack = stack[:n]
			m.frames = append(m.frames, frame{fn: f, code: c, pc: pc, base: base, saves: saves})
			// The numbers of a function are in the ibase of its call.
			c, pc, base = &f.code, 0, m.ibase
		case opReturn:
			f := m.frames[len(m.frames)-1]
			m.frames[len(m.frames)-1] = frame{}
			m.frames = m.frames[:len(m.frames)-1]
			m.restore(f.saves)
			c, pc, base = f.code, f.pc, f.base
		case opLength:
			var d int
			if d, err = m.digits(stack[n-1]); err == nil {
				stack[n-1] = num{small: int64(d)}
			}
		case opScaleOf:
			stack[n-1] = num{small: int64(stack[n-1].scale)}
		case opRoot:
			var r num
			r, err = m.root(stack[n-1], m.scale)
			if m.stop() {
				return 0, true, nil
			}
			stack[n-1] = r
		case opRead:
			var r num
			if r, err = m.read(); err == nil {
				stack = append(stack, r)
			}
		case opRandom:
			if m.random == nil {
				m.random = rand.New(rand.NewPCG(m.seed(), 0))
			}
			stack = append(stack, num{small: m.random.Int64N(1 << 31)})
		}
		if err != nil {
			return in.addr, false, err
		}
	}
}

// index returns the index v of the array id.
func (m *machine) index(id int32, v num) (int, error) {
	if i, ok := m.int64(v); ok && i >= 0 && i <= maxIndex {
		return int(i), nil
	}
	return 0, fault("Array " + m.arrayNames[id] + " subscript out of bounds.")
}

// element returns the array id, to change it.
func (m *machine) element(id int32) *array {
	if m.arrays[id] == nil {
		m.arrays[id] = new(array)
	}
	return m.arrays[id]
}

// write writes the number n, with a newline when line is true.
func (m *machine) write(n num, line bool) error {
	b, err := m.format(m.out.row[:0], n, m.obase)
	if err != nil {
		return err
	}
	if m.stop() {
		return nil
	}
	m.out.number(b)
	if line {
		m.out.newline()
	}
	if cap(b) <= 1<<16 {
		m.out.row = b[:0]
	}
	return nil
}

// special returns the value of the special variable v.
func (m *machine) special(v int32) num {
	switch v {
	case varIbase:
		return num{small: int64(m.ibase)}
	case varObase:
		return num{small: int64(m.obase)}
	case varScale:
		return num{small: int64(m.scale)}
	case varHistory:
		return num{small: int64(m.history)}
	}
	return m.last
}

// setSpecial changes the special variable v. A value out of its limits
// gives a warning, and the nearest value.
func (m *machine) setSpecial(v int32, n num, addr int32) {
	if v == varLast {
		m.last = n
		return
	}
	i, ok := m.int64(n)
	if !ok || i > maxScale {
		i = maxScale + 1
	}
	if n.sign() < 0 {
		i = -1
	}
	switch v {
	case varIbase:
		most := int64(36)
		if m.mode == modeStandard {
			most = 16
		}
		switch {
		case i < 0:
			m.warn(addr, "negative ibase, set to 2")
			i = 2
		case i < 2:
			m.warn(addr, "ibase too small, set to 2")
			i = 2
		case i > most:
			m.warn(addr, "ibase too large, set to %d", most)
			i = most
		case i > 16 && m.mode == modeWarn:
			m.warn(addr, "ibase larger than 16 is non-standard")
		}
		m.ibase = int(i)
	case varObase:
		switch {
		case i < 0:
			m.warn(addr, "negative obase, set to 2")
			i = 2
		case i < 2:
			m.warn(addr, "obase too small, set to 2")
			i = 2
		case i > maxScale:
			m.warn(addr, "obase too large, set to %d", int64(maxScale))
			i = maxScale
		}
		m.obase = int(i)
	case varScale:
		switch {
		case i < 0:
			m.warn(addr, "negative scale, set to 0")
			i = 0
		case i > maxScale:
			m.warn(addr, "scale too large, set to %d", int64(maxScale))
			i = maxScale
		}
		m.scale = int(i)
	case varHistory:
		if i > maxScale {
			m.warn(addr, "history too large, set to unlimited")
			i = -1
		}
		m.history = int(i)
	}
}

// stepSpecial adds 1 to the special variable v, or takes 1 away.
func (m *machine) stepSpecial(v int32, up bool, addr int32) error {
	by := 1
	if !up {
		by = -1
	}
	switch v {
	case varIbase:
		switch {
		case up && m.ibase >= 16:
			m.warn(addr, "ibase too big in ++")
		case !up && m.ibase <= 2:
			m.warn(addr, "ibase too small in --")
		default:
			m.ibase += by
		}
	case varObase:
		switch {
		case up && m.obase >= maxScale:
			m.warn(addr, "obase too big in ++")
		case !up && m.obase <= 2:
			m.warn(addr, "obase too small in --")
		default:
			m.obase += by
		}
	case varScale:
		switch {
		case up && m.scale >= maxScale:
			m.warn(addr, "Scale too big in ++")
		case !up && m.scale <= 0:
			m.warn(addr, "scale can not be negative in -- ")
		default:
			m.scale += by
		}
	case varHistory:
		switch {
		case up && m.history >= maxScale:
			m.warn(addr, "history set to unlimited")
			m.history = -1
		case up && m.history < 0:
			m.warn(addr, "history set to unlimited")
		case !up && m.history <= 0:
			m.warn(addr, "history is negative, set to unlimited")
			m.history = -1
		default:
			m.history += by
		}
	default:
		n, err := m.add(m.last, num{small: int64(by)})
		if err != nil {
			return err
		}
		m.last = n
	}
	return nil
}

// read reads a number for the function read from the standard input. It
// follows GNU bc: white space comes first, then a sign, digits and
// letters, and the character after the number is gone. A backslash before
// a newline goes on with the next line. A character that starts no number
// gives 0.
func (m *machine) read() (num, error) {
	m.out.flush()
	next := func() int {
		c := m.in.readByte()
		if c == '\\' {
			if c = m.in.readByte(); c == '\n' {
				c = m.in.readByte()
			}
		}
		return c
	}
	c := next()
	for c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
		c = next()
	}
	if c < 0 {
		return num{}, errInput
	}
	neg := false
	if c == '-' || c == '+' {
		neg = c == '-'
		c = next()
	}
	var b []byte
	point := false
	for {
		switch {
		case c >= 'a' && c <= 'z':
			c += 'A' - 'a'
		case isDigit(c):
		case c == '.' && !point:
			point = true
			b = append(b, '.')
			// GNU bc takes any character after the point as a digit.
			if c = next(); !isDigit(c) && (c < 'a' || c > 'z') {
				if c > ' ' {
					b = append(b, 'Z')
					c = next()
				}
			}
			continue
		default:
			n, err := m.parse(string(b), m.ibase)
			if neg {
				n = n.neg()
			}
			return n, err
		}
		b = append(b, byte(c))
		if len(b) > maxBits/3 {
			return num{}, ErrTooLarge
		}
		c = next()
	}
}
