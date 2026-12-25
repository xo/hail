// The grammar of bc: that of POSIX, with the extensions of GNU bc that its
// manual names. goyacc makes grammar.go from it:
//
//	go generate ./applets/bc
//
// The rules emit the code of the machine in machine.go. After a syntax
// error the parser goes on at the next line or statement, as GNU bc does,
// and does not run the block with the error.

%{

package bc

%}

%union {
	text string
	num  int
	kind kind
	name place
	list []param
}

%token <text> NUMBER NAME STRING
%token <num> NEWLINE AND OR NOT INCR ASSIGN RELATION
%token AUTO BREAK CONTINUE DEFINE ELSE FOR HALT IF LENGTH LIMITS PRINT QUIT
%token RANDOM READ RETURN SQRT VOID WARRANTY WHILE
%token <num> SCALE SPECIAL

%left OR
%left AND
%nonassoc NOT
%left RELATION
%right ASSIGN
%left '+' '-'
%left '*' '/' '%'
%right '^'
%nonassoc MINUS
%nonassoc INCR

%type <num> void
%type <kind> expression optional_expression
%type <name> named
%type <list> parameters list autos

%%

program:
	| program item
	{
		if !yylex.(*parser).endItem() {
			return 0
		}
	}
	;

item: line NEWLINE
	{
		if !yylex.(*parser).run() {
			return 0
		}
	}
	| function
	| error NEWLINE
	{
		// Report the next error, however near it is.
		Errflag = 0
	}
	;

line:
	| recovered
	| line ';'
	| line ';' recovered
	;

body:
	| recovered
	| body NEWLINE
	| body NEWLINE recovered
	| body ';'
	| body ';' recovered
	;

recovered: statement
	| error statement
	;

statement: WARRANTY
	{
		yylex.(*parser).warranty()
	}
	| LIMITS
	{
		yylex.(*parser).limits()
	}
	| expression
	{
		yylex.(*parser).show($1)
	}
	| STRING
	{
		yylex.(*parser).text(opText, $1)
	}
	| BREAK
	{
		yylex.(*parser).leave(false)
	}
	| CONTINUE
	{
		yylex.(*parser).leave(true)
	}
	| QUIT
	{
		yylex.(*parser).quit()
		return 0
	}
	| HALT
	{
		yylex.(*parser).emit(opHalt, 0)
	}
	| RETURN result
	{
		yylex.(*parser).giveBack()
	}
	| FOR
	{
		p := yylex.(*parser)
		p.startLoop()
		p.open(true, false)
	}
	'(' optional_expression ';'
	{
		p := yylex.(*parser)
		p.forPart($4, 0)
	}
	optional_expression ';'
	{
		p := yylex.(*parser)
		p.forPart($7, 1)
	}
	optional_expression ')'
	{
		p := yylex.(*parser)
		p.forPart($10, 2)
	}
	optional_newline statement
	{
		p := yylex.(*parser)
		p.endLoop()
	}
	| IF '(' expression ')'
	{
		p := yylex.(*parser)
		p.need($3, "void expression")
		p.startIf()
	}
	optional_newline statement otherwise
	{
		p := yylex.(*parser)
		p.endIf()
	}
	| WHILE
	{
		p := yylex.(*parser)
		p.startLoop()
		p.open(false, true)
		p.mark(p.loop().again)
	}
	'(' expression
	{
		p := yylex.(*parser)
		p.need($4, "void expression")
		p.jump(opJumpZero, p.loop().out)
		p.open(true, true)
	}
	')' optional_newline statement
	{
		p := yylex.(*parser)
		p.endLoop()
	}
	| '{' body '}'
	| PRINT
	{
		yylex.(*parser).warn("print statement")
	}
	prints
	;

otherwise:
	| ELSE
	{
		p := yylex.(*parser)
		p.warn("else clause in if statement")
		p.startElse()
	}
	optional_newline statement
	;

prints: print
	| print ',' prints
	;

print: STRING
	{
		yylex.(*parser).text(opPrintText, $1)
	}
	| expression
	{
		p := yylex.(*parser)
		p.need($1, "void expression in print")
		p.emit(opPrint, 0)
	}
	;

result:
	{
		yylex.(*parser).emit(opZero, 0)
	}
	| expression
	{
		yylex.(*parser).result($1)
	}
	;

optional_newline:
	| NEWLINE
	{
		yylex.(*parser).warn("newline not allowed")
	}
	;

function: DEFINE void NAME '(' parameters ')' optional_newline '{' line_end autos
	{
		p := yylex.(*parser)
		p.startFunction($3, $2 != 0)
		p.declare($5, $10)
	}
	body '}'
	{
		p := yylex.(*parser)
		p.endFunction()
	}
	;

void:
	{
		$$ = 0
	}
	| VOID
	{
		yylex.(*parser).warn("void functions")
		$$ = 1
	}
	;

line_end:
	{
		yylex.(*parser).warn("End of line required")
	}
	| NEWLINE
	| line_end NEWLINE
	{
		yylex.(*parser).warn("Too many end of lines")
	}
	;

parameters:
	{
		$$ = nil
	}
	| list
	;

autos:
	{
		$$ = nil
	}
	| AUTO list NEWLINE
	{
		$$ = $2
	}
	| AUTO list ';'
	{
		$$ = $2
	}
	;

list: NAME
	{
		$$ = []param{yylex.(*parser).param($1, false, false)}
	}
	| NAME '[' ']'
	{
		$$ = []param{yylex.(*parser).param($1, true, false)}
	}
	| by_name NAME '[' ']'
	{
		$$ = []param{yylex.(*parser).param($2, true, true)}
	}
	| list ',' NAME
	{
		$$ = append($1, yylex.(*parser).param($3, false, false))
	}
	| list ',' NAME '[' ']'
	{
		$$ = append($1, yylex.(*parser).param($3, true, false))
	}
	| list ',' by_name NAME '[' ']'
	{
		$$ = append($1, yylex.(*parser).param($4, true, true))
	}
	;

by_name: '*'
	| '&'
	;

arguments:
	| argument_list
	;

argument_list: argument
	| argument_list ',' argument
	;

argument: expression
	{
		p := yylex.(*parser)
		p.need($1, "void argument")
		p.compared($1, "comparison in argument")
		p.addArg(argNumber)
	}
	| NAME '[' ']'
	{
		p := yylex.(*parser)
		p.emit(opArray, p.arrayID($1))
		p.addArg(argArray)
	}
	;

optional_expression:
	{
		$$ = kind{}
		yylex.(*parser).noExpression()
	}
	| expression
	{
		$$ = $1
		$$.given = true
	}
	;

expression: named ASSIGN
	{
		yylex.(*parser).startAssign($1, $2)
	}
	expression
	{
		p := yylex.(*parser)
		p.need($4, "Assignment of a void expression")
		p.endAssign($1, $2)
		$$ = kind{}
	}
	| expression AND
	{
		p := yylex.(*parser)
		p.warn("&& operator")
		p.startAnd()
	}
	expression
	{
		p := yylex.(*parser)
		p.need2($1, $4, "void expression with &&")
		p.endAnd()
		$$ = join($1, $4)
	}
	| expression OR
	{
		p := yylex.(*parser)
		p.warn("|| operator")
		p.startOr()
	}
	expression
	{
		p := yylex.(*parser)
		p.need2($1, $4, "void expression with ||")
		p.endOr()
		$$ = join($1, $4)
	}
	| NOT expression
	{
		p := yylex.(*parser)
		p.need($2, "void expression with !")
		p.warn("! operator")
		p.emit(opNot, 0)
		$$ = kind{shown: $2.shown, compares: $2.compares}
	}
	| expression RELATION expression
	{
		p := yylex.(*parser)
		p.need2($1, $3, "void expression with comparison")
		p.emit(opcode($2), 0)
		$$ = kind{shown: true, compares: true}
	}
	| expression '+' expression
	{
		$$ = yylex.(*parser).binary(opAdd, $1, $3)
	}
	| expression '-' expression
	{
		$$ = yylex.(*parser).binary(opSub, $1, $3)
	}
	| expression '*' expression
	{
		$$ = yylex.(*parser).binary(opMul, $1, $3)
	}
	| expression '/' expression
	{
		$$ = yylex.(*parser).binary(opDiv, $1, $3)
	}
	| expression '%' expression
	{
		$$ = yylex.(*parser).binary(opMod, $1, $3)
	}
	| expression '^' expression
	{
		$$ = yylex.(*parser).binary(opPow, $1, $3)
	}
	| '-' expression %prec MINUS
	{
		p := yylex.(*parser)
		p.need($2, "void expression with unary -")
		p.emit(opNeg, 0)
		$$ = kind{shown: $2.shown, compares: $2.compares}
	}
	| named
	{
		yylex.(*parser).load($1)
		$$ = kind{shown: true}
	}
	| NUMBER
	{
		yylex.(*parser).constant($1)
		$$ = kind{shown: true}
	}
	| '(' expression ')'
	{
		yylex.(*parser).need($2, "void expression in parenthesis")
		$$ = kind{shown: true, compares: $2.compares, wrapped: true, void: $2.void}
	}
	| NAME '('
	{
		yylex.(*parser).startCall()
	}
	arguments ')'
	{
		$$ = kind{shown: true, void: yylex.(*parser).endCall($1)}
	}
	| INCR named
	{
		yylex.(*parser).step($2, $1, true)
		$$ = kind{shown: true}
	}
	| named INCR
	{
		yylex.(*parser).step($1, $2, false)
		$$ = kind{shown: true}
	}
	| LENGTH '(' expression ')'
	{
		p := yylex.(*parser)
		p.need($3, "void expression in length()")
		p.emit(opLength, 0)
		$$ = kind{shown: true}
	}
	| SQRT '(' expression ')'
	{
		p := yylex.(*parser)
		p.need($3, "void expression in sqrt()")
		p.emit(opRoot, 0)
		$$ = kind{shown: true}
	}
	| SCALE '(' expression ')'
	{
		p := yylex.(*parser)
		p.need($3, "void expression in scale()")
		p.emit(opScaleOf, 0)
		$$ = kind{shown: true}
	}
	| READ '(' ')'
	{
		p := yylex.(*parser)
		p.warn("read function")
		p.emit(opRead, 0)
		$$ = kind{shown: true}
	}
	| RANDOM '(' ')'
	{
		p := yylex.(*parser)
		p.warn("random function")
		p.emit(opRandom, 0)
		$$ = kind{shown: true}
	}
	;

named: NAME
	{
		$$ = place{id: yylex.(*parser).variableID($1)}
	}
	| NAME '[' expression ']'
	{
		p := yylex.(*parser)
		p.need($3, "void expression as subscript")
		p.compared($3, "comparison in subscript")
		$$ = place{id: p.arrayID($1), array: true}
	}
	| SPECIAL
	{
		$$ = place{id: yylex.(*parser).special($1)}
	}
	| SCALE
	{
		$$ = place{id: varScale}
	}
	;
