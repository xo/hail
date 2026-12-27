package sshd

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshconf"
)

// kind is the form of the value of a keyword of sshd_config.
type kind int

// The forms of a value.
const (
	// unused is a keyword that sshd takes and does not act on, and that
	// makes the server no less strict when it is left out.
	unused    kind = iota
	flag           // yes or no
	word           // one word
	raw            // the rest of the line, a command
	port           // a port
	number         // a number that is not negative
	length         // a time
	many           // words that add to those of the lines before
	rest           // words of one line, where the first line wins
	subsystem      // a name and a command
	// strict is a keyword that restricts the server in a way that sshd
	// does not have. sshd does not start with a value other than none,
	// because it would allow more than the file says.
	strict
)

// keyword describes a keyword of sshd_config.
type keyword struct {
	kind kind
	// match is true when the keyword can follow a line Match.
	match bool
	// words holds the only values of a keyword of the kind word.
	words []string
}

// yesNo holds the words of a flag that also takes other words.
var yesNo = []string{"yes", "true", "no", "false"}

// keywords holds the keywords of sshd_config of OpenSSH 10.6, in lower case.
var keywords = map[string]keyword{
	"acceptenv": {many, true, nil}, "addressfamily": {word, false, []string{"any", "inet", "inet6"}},
	"agentsocketpath": {unused, false, nil}, "allowagentforwarding": {flag, true, nil},
	"allowgroups":                {many, true, nil},
	"allowstreamlocalforwarding": {word, true, append([]string{"all", "local", "remote"}, yesNo...)},
	"allowtcpforwarding":         {word, true, append([]string{"all", "local", "remote"}, yesNo...)},
	"allowusers":                 {many, true, nil}, "authenticationmethods": {rest, true, nil},
	"authorizedkeyscommand": {unused, true, nil}, "authorizedkeyscommanduser": {unused, true, nil},
	"authorizedkeysfile": {rest, true, nil}, "authorizedprincipalscommand": {unused, true, nil},
	"authorizedprincipalscommanduser": {unused, true, nil}, "authorizedprincipalsfile": {unused, true, nil},
	"banner": {word, true, nil}, "casignaturealgorithms": {unused, true, nil},
	"channeltimeout": {unused, true, nil}, "chrootdirectory": {strict, true, nil}, "ciphers": {word, false, nil},
	"clientalivecountmax": {number, true, nil}, "clientaliveinterval": {length, true, nil},
	"compression": {unused, false, nil}, "denygroups": {many, true, nil}, "denyusers": {many, true, nil},
	"disableforwarding": {flag, true, nil}, "exposeauthinfo": {unused, true, nil},
	"fingerprinthash": {unused, false, nil}, "forcecommand": {raw, true, nil},
	"gatewayports":         {word, true, append([]string{"clientspecified"}, yesNo...)},
	"gssapiauthentication": {unused, true, nil}, "gssapicleanupcredentials": {unused, false, nil},
	"gssapidelegatecredentials": {unused, true, nil}, "gssapistrictacceptorcheck": {unused, false, nil},
	"hostbasedacceptedalgorithms": {unused, true, nil}, "hostbasedauthentication": {unused, true, nil},
	"hostbasedusesnamefrompacketonly": {unused, true, nil}, "hostcertificate": {unused, false, nil},
	"hostkey": {many, false, nil}, "hostkeyagent": {unused, false, nil}, "hostkeyalgorithms": {word, false, nil},
	"ignorerhosts": {unused, true, nil}, "ignoreuserknownhosts": {unused, false, nil}, "ipqos": {unused, true, nil},
	"kbdinteractiveauthentication": {flag, true, nil}, "kerberosauthentication": {unused, true, nil},
	"kerberosgetafstoken": {unused, false, nil}, "kerberosorlocalpasswd": {unused, false, nil},
	"kerberosticketcleanup": {unused, false, nil}, "kexalgorithms": {word, false, nil},
	"listenaddress": {many, false, nil}, "logingracetime": {length, false, nil},
	"loglevel":   {word, true, []string{"quiet", "fatal", "error", "info", "verbose", "debug", "debug1", "debug2", "debug3"}},
	"logverbose": {unused, false, nil}, "macs": {word, false, nil}, "maxauthtries": {number, true, nil},
	"maxsessions": {number, true, nil}, "maxstartups": {word, false, nil}, "modulifile": {unused, false, nil},
	"pamservicename": {unused, true, nil}, "passwordauthentication": {flag, true, nil},
	"permitemptypasswords": {unused, true, nil}, "permitlisten": {rest, true, nil}, "permitopen": {rest, true, nil},
	"permitrootlogin": {word, true, append([]string{"prohibit-password", "without-password", "forced-commands-only"}, yesNo...)},
	"permittty":       {flag, true, nil}, "permittunnel": {unused, true, nil}, "permituserenvironment": {word, false, nil},
	"permituserrc": {unused, true, nil}, "persourcemaxstartups": {unused, false, nil},
	"persourcenetblocksize": {unused, false, nil}, "persourcepenalties": {unused, false, nil},
	"persourcepenaltyexemptlist": {unused, false, nil}, "pidfile": {word, false, nil}, "port": {port, false, nil},
	"printlastlog": {unused, false, nil}, "printmotd": {unused, false, nil},
	"pubkeyacceptedalgorithms": {word, true, nil}, "pubkeyauthentication": {flag, true, nil},
	"pubkeyauthoptions": {strict, true, nil}, "rdomain": {strict, true, nil}, "refuseconnection": {flag, true, nil},
	"rekeylimit": {unused, true, nil}, "requiredrsasize": {number, false, nil}, "revokedkeys": {word, true, nil},
	"securitykeyprovider": {unused, false, nil}, "setenv": {many, true, nil}, "sshdauthpath": {unused, false, nil},
	"sshdsessionpath": {unused, false, nil}, "streamlocalbindmask": {unused, true, nil},
	"streamlocalbindunlink": {flag, true, nil}, "strictmodes": {flag, false, nil}, "subsystem": {subsystem, false, nil},
	"syslogfacility": {word, false, facilityNames}, "tcpkeepalive": {unused, false, nil},
	"trustedusercakeys": {unused, true, nil}, "unusedconnectiontimeout": {unused, true, nil},
	"usedns": {unused, false, nil}, "usepam": {unused, false, nil}, "versionaddendum": {unused, false, nil},
	"warnweakcrypto": {unused, false, nil}, "x11displayoffset": {unused, true, nil}, "x11forwarding": {unused, true, nil},
	"x11uselocalhost": {unused, true, nil}, "xauthlocation": {unused, false, nil},
}

// aliases holds the old names of keywords.
var aliases = map[string]string{
	"challengeresponseauthentication": "kbdinteractiveauthentication",
	"skeyauthentication":              "kbdinteractiveauthentication",
	"pubkeyacceptedkeytypes":          "pubkeyacceptedalgorithms",
	"hostbasedacceptedkeytypes":       "hostbasedacceptedalgorithms",
	"dsaauthentication":               "pubkeyauthentication",
}

// deprecated holds keywords of old releases, which OpenSSH takes and does
// not act on.
var deprecated = []string{
	"protocol", "keyregenerationinterval", "serverkeybits", "rhostsauthentication", "rhostsrsaauthentication",
	"rsaauthentication", "useprivilegeseparation", "uselogin", "checkmail", "pamauthenticationviakbdint",
	"verifyreversemapping", "reversemappingcheck", "authorizedkeysfile2", "cipher",
}

// noticed holds the unused keywords whose loss a person must hear of,
// because the server then does less than the file says.
var noticed = []string{
	"authorizedkeyscommand", "trustedusercakeys", "hostcertificate", "hostkeyagent", "usepam",
	"persourcemaxstartups", "persourcepenalties", "channeltimeout", "unusedconnectiontimeout",
	"gssapiauthentication", "kerberosauthentication", "hostbasedauthentication", "x11forwarding",
}

// algorithmKeys holds the keywords whose value is a list of algorithms.
var algorithmKeys = map[string]sshconf.AlgorithmKind{
	"ciphers": sshconf.Ciphers, "macs": sshconf.MACs, "kexalgorithms": sshconf.KeyExchanges,
	"hostkeyalgorithms": sshconf.HostKeys, "pubkeyacceptedalgorithms": sshconf.PublicKeys,
}

// criteria is the condition of one line Match.
type criteria [][2]string

// directive is one line of the configuration that sets a keyword.
type directive struct {
	key  string
	line sshconf.Line
	// when holds the lines Match that must all apply.
	when []criteria
}

// file is the whole configuration, with the files of Include in it.
type file struct {
	inv        *applet.Invocation
	directives []directive
	// included counts the files that Include read.
	included int
	// notices holds the messages about keywords that have no effect.
	notices []string
}

// configError is the error of a wrong line. Its text is the whole message.
type configError struct {
	text   string
	status int
}

func (e *configError) Error() string {
	return e.text
}

// badLine returns the error of a line that ends the read at once.
func badLine(format string, args ...any) error {
	return &configError{fmt.Sprintf(format, args...), statusConfig}
}

// The status of an error of the configuration, of the end by SIGQUIT, and of
// any other error.
const (
	statusConfig = 255
	statusSignal = 255
	statusError  = 1
)

// systemDir is the folder of a relative path of Include.
const systemDir = "/etc/ssh"

// option adds the line of an option -o. The options come before the file,
// and the first value of a keyword wins, so they win.
func (f *file) option(text string) error {
	l, ok := sshconf.ParseLine(text)
	if !ok {
		return nil
	}
	l.File = "command-line"
	known, err := f.add(&l, nil, 0)
	if err != nil {
		return err
	}
	if !known {
		return &configError{fmt.Sprintf("command-line: line 0: Bad configuration option: %s", l.Keyword), statusError}
	}
	return nil
}

// read reads the configuration file at the path p, under the conditions
// when.
func (f *file) read(p string, when []criteria, depth int) error {
	data, err := sshconf.ReadFile(f.inv, p, sshconf.MaxFile)
	if err != nil {
		return err
	}
	outer := slices.Clip(when)
	bad := 0
	for _, l := range sshconf.Lines(p, data) {
		if l.Err != nil {
			f.report("%s line %d: invalid quotes", l.File, l.Num)
			bad++
			continue
		}
		if len(l.Args) == 0 {
			f.report("%s line %d: no argument after keyword \"%s\"", l.File, l.Num, l.Keyword)
			bad++
			continue
		}
		if l.Key() == "match" {
			crit, err := parseMatch(&l)
			if err != nil {
				return err
			}
			when = append(outer, crit)
			continue
		}
		known, err := f.add(&l, when, depth)
		if errors.Is(err, errExtra) {
			f.report("%s", err)
			bad++
			continue
		}
		if err != nil {
			return err
		}
		if !known {
			f.report("%s: line %d: Bad configuration option: %s", l.File, l.Num, l.Keyword)
			bad++
		}
	}
	if bad > 0 {
		return badLine("%s: terminating, %d bad configuration options", p, bad)
	}
	return nil
}

// report writes the message of a wrong line after which the read goes on.
func (f *file) report(format string, args ...any) {
	fmt.Fprintf(f.inv.Stderr, format+"\r\n", args...)
}

// errExtra is the error of a line with more words than its keyword takes.
var errExtra = errors.New("extra arguments at end of line")

// add checks the line l and keeps it. known is false for a keyword that
// OpenSSH does not have.
func (f *file) add(l *sshconf.Line, when []criteria, depth int) (known bool, err error) {
	key := l.Key()
	if a, ok := aliases[key]; ok {
		key = a
	}
	if key == "include" {
		return true, f.include(l, when, depth)
	}
	k, ok := keywords[key]
	if !ok {
		return slices.Contains(deprecated, key), nil
	}
	fail := func(format string, args ...any) (bool, error) {
		return true, badLine("%s line %d: %s", l.File, l.Num, fmt.Sprintf(format, args...))
	}
	if l.Err != nil {
		return fail("invalid quotes")
	}
	if len(l.Args) == 0 || l.Args[0] == "" {
		return fail("no argument after keyword \"%s\"", l.Keyword)
	}
	if len(when) > 0 && !k.match {
		return fail("Directive '%s' is not allowed within a Match block", l.Keyword)
	}
	v := l.Args[0]
	single := true
	switch k.kind {
	case unused:
		single = false
		if on, isFlag := sshconf.ParseBool(v); slices.Contains(noticed, key) && !strings.EqualFold(v, "none") && (on || !isFlag) {
			f.notices = append(f.notices, fmt.Sprintf("%s line %d: %s has no effect in the applet sshd of hail", l.File, l.Num, l.Keyword))
		}
	case strict:
		single = false
		if !strings.EqualFold(v, "none") {
			return fail("%s is not supported by the applet sshd of hail", l.Keyword)
		}
	case raw, many, rest:
		single = false
	case flag:
		if _, ok := sshconf.ParseBool(v); !ok {
			return fail("unsupported option \"%s\".", v)
		}
	case word:
		if k.words != nil && !slices.Contains(k.words, strings.ToLower(v)) {
			switch key {
			case "loglevel":
				return fail("unsupported log level '%s'", v)
			case "syslogfacility":
				return fail("unsupported log facility '%s'", v)
			}
			return fail("unsupported option \"%s\".", v)
		}
	case port:
		if _, ok := sshconf.ParsePort(v); !ok {
			return fail("Badly formatted port number.")
		}
	case number:
		if n, err := strconv.ParseUint(v, 10, 31); err != nil || n > 1<<20 {
			return fail("%s integer value invalid.", l.Keyword)
		}
	case length:
		if _, ok := sshconf.ParseTime(v); !ok {
			return fail("invalid time value.")
		}
	case subsystem:
		if len(l.Args) < 2 {
			return fail("Subsystem missing argument.")
		}
		single = false
	}
	if single && len(l.Args) > 1 {
		return true, fmt.Errorf("%s line %d: keyword %s %w", l.File, l.Num, l.Keyword, errExtra)
	}
	if text := checkValue(l.Keyword, key, l.Args); text != "" {
		return fail("%s", text)
	}
	f.directives = append(f.directives, directive{key: key, line: *l, when: when})
	return true, nil
}

// checkValue checks the values of a keyword whose form is its own. It
// returns the message of an error, or "".
func checkValue(name, key string, args []string) string {
	v := args[0]
	if k, ok := algorithmKeys[key]; ok && len(sshconf.Algorithms(k, v)) == 0 {
		switch key {
		case "ciphers":
			return fmt.Sprintf("Bad SSH2 cipher spec '%s'.", v)
		case "macs":
			return fmt.Sprintf("Bad SSH2 mac spec '%s'.", v)
		case "kexalgorithms":
			return fmt.Sprintf("Bad SSH2 KexAlgorithms '%s'.", v)
		}
		return fmt.Sprintf("Bad key types '%s'.", v)
	}
	switch key {
	case "authenticationmethods":
		// The applet has publickey only, so any other list would let a
		// user in with less than the file asks for.
		for _, a := range args {
			if a != "any" && a != "publickey" {
				return fmt.Sprintf("AuthenticationMethods %s is not supported by the applet sshd of hail", a)
			}
		}
	case "maxstartups":
		if _, _, _, ok := parseStartups(v); !ok {
			return "Invalid MaxStartups spec."
		}
	case "listenaddress":
		if _, _, ok := parseListen(v); !ok {
			return "bad address: " + v
		}
	case "permitopen", "permitlisten":
		for _, a := range args {
			if _, ok := parsePermit(a, key == "permitlisten"); !ok && !isAnyNone(a) {
				return name + " bad port number"
			}
		}
	case "setenv":
		for _, a := range args {
			if !strings.Contains(a, "=") {
				return "Invalid environment."
			}
		}
	}
	return ""
}

// isAnyNone reports whether v is a word that stands for every end or for
// no end of a forwarding.
func isAnyNone(v string) bool {
	return v == "any" || v == "none"
}

// parsePermit reads an end that a forwarding can have: "host:port", where
// either part can be '*'. A listen end can be a port alone.
func parsePermit(v string, listen bool) (sshconf.Endpoint, bool) {
	if e, ok := sshconf.ParseHostPort(v, true); ok {
		return e, true
	}
	if !listen {
		return sshconf.Endpoint{}, false
	}
	if v == "*" {
		return sshconf.Endpoint{Host: "*"}, true
	}
	p, ok := sshconf.ParsePort(v)
	return sshconf.Endpoint{Host: "*", Port: p}, ok
}

// parseStartups reads the value of MaxStartups: "full" or
// "start:rate:full".
func parseStartups(v string) (start, rate, full int, ok bool) {
	parts := strings.Split(v, ":")
	n := make([]int, len(parts))
	for i, p := range parts {
		u, err := strconv.ParseUint(p, 10, 16)
		if err != nil {
			return 0, 0, 0, false
		}
		n[i] = int(u)
	}
	switch {
	case len(n) == 1 && n[0] > 0:
		return n[0], 100, n[0], true
	case len(n) == 3 && n[0] > 0 && n[1] >= 1 && n[1] <= 100 && n[0] <= n[2]:
		return n[0], n[1], n[2], true
	}
	return 0, 0, 0, false
}

// parseListen reads the value of ListenAddress: a host, "host:port" or
// "[host]:port". port is 0 when the value has none.
func parseListen(v string) (host string, port int, ok bool) {
	if !strings.HasPrefix(v, "[") && strings.Count(v, ":") > 1 {
		return v, 0, true
	}
	if e, ok := sshconf.ParseHostPort(v, false); ok {
		return e.Host, e.Port, true
	}
	v = strings.TrimSuffix(strings.TrimPrefix(v, "["), "]")
	return v, 0, v != "" && !strings.ContainsAny(v, "[]/ ") && strings.Count(v, ":") != 1
}

// include reads the files of a line Include.
func (f *file) include(l *sshconf.Line, when []criteria, depth int) error {
	if depth >= sshconf.MaxDepth {
		return badLine("%s line %d: Too many recursive configuration includes", l.File, l.Num)
	}
	for _, p := range l.Args {
		names, err := sshconf.Glob(f.inv, systemDir, p)
		if err != nil {
			return badLine("%s line %d: %s", l.File, l.Num, err)
		}
		for _, n := range names {
			if f.included++; f.included > sshconf.MaxIncludes {
				return badLine("%s line %d: Too many files of Include", l.File, l.Num)
			}
			if err := f.read(n, when, depth+1); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// parseMatch reads a line Match.
func parseMatch(l *sshconf.Line) (criteria, error) {
	crit, ok := sshconf.Criteria(l.Args)
	if !ok {
		return nil, badLine("%s line %d: Bad Match condition", l.File, l.Num)
	}
	bad := func(format string, args ...any) (criteria, error) {
		return nil, badLine("%s\r\n%s line %d: Bad Match condition", fmt.Sprintf(format, args...), l.File, l.Num)
	}
	for _, c := range crit {
		switch c[0] {
		case "all":
			if len(crit) != 1 {
				return bad("'all' cannot be combined with other Match attributes")
			}
		case "user", "group", "host", "invalid-user":
		case "address", "localaddress":
			if _, ok := sshconf.MatchAddr("127.0.0.1", c[1]); !ok {
				return nil, badLine("Invalid Match address argument '%s' at line %d", c[1], l.Num)
			}
		case "localport":
			if _, ok := sshconf.ParsePort(c[1]); !ok {
				return bad("Invalid LocalPort '%s' on Match line", c[1])
			}
		default:
			return bad("Unsupported Match attribute %s", c[0])
		}
	}
	return crit, nil
}

// peer is what a line Match can ask of a connection.
type peer struct {
	user   string
	known  bool // the server can run a session of the user
	groups []string
	addr   string
	port   int
	laddr  string
	lport  int
}

// applies reports whether the condition holds for the connection p.
func (c criteria) applies(p *peer) bool {
	for _, cr := range c {
		hit := false
		switch cr[0] {
		case "all":
			hit = true
		case "invalid-user":
			hit = !p.known
		case "user":
			hit = sshconf.MatchList(p.user, cr[1]) == sshconf.Matched
		case "group":
			hit = matchGroups(p.groups, strings.Split(cr[1], ","))
		case "host":
			// The server never looks up the name of the address.
			hit = sshconf.MatchList(p.addr, cr[1]) == sshconf.Matched
		case "address":
			v, _ := sshconf.MatchAddr(p.addr, cr[1])
			hit = v == sshconf.Matched
		case "localaddress":
			v, _ := sshconf.MatchAddr(p.laddr, cr[1])
			hit = v == sshconf.Matched
		case "localport":
			n, _ := sshconf.ParsePort(cr[1])
			hit = n == p.lport
		}
		if !hit {
			return false
		}
	}
	return true
}

// matchGroups reports whether a group matches the patterns and none
// matches a negated one.
func matchGroups(groups, patterns []string) bool {
	found := false
	for _, g := range groups {
		switch sshconf.MatchWords(g, patterns) {
		case sshconf.Negated:
			return false
		case sshconf.Matched:
			found = true
		}
	}
	return found
}

// settings is the configuration of the server, or of one connection.
type settings struct {
	one        map[string]string
	all        map[string][]string
	subsystems map[string]string
}

// settings returns the configuration for the connection p. Without p, the
// lines after a line Match do not apply.
func (f *file) settings(p *peer) *settings {
	s := &settings{one: map[string]string{}, all: map[string][]string{}, subsystems: map[string]string{}}
	for i := range f.directives {
		d := &f.directives[i]
		if len(d.when) > 0 && (p == nil || slices.ContainsFunc(d.when, func(c criteria) bool { return !c.applies(p) })) {
			continue
		}
		switch keywords[d.key].kind {
		case unused, strict:
		case many, port:
			s.all[d.key] = append(s.all[d.key], d.line.Args...)
		case rest:
			if _, ok := s.all[d.key]; !ok {
				s.all[d.key] = d.line.Args
			}
		case subsystem:
			if name := d.line.Args[0]; s.subsystems[name] == "" {
				_, command, _ := strings.Cut(d.line.Raw, name)
				s.subsystems[name] = strings.TrimLeft(command, "\" \t")
			}
		default:
			v := d.line.Args[0]
			if keywords[d.key].kind == raw {
				v = d.line.Raw
			}
			if _, ok := s.one[d.key]; !ok {
				s.one[d.key] = v
			}
		}
	}
	return s
}

// get returns the value of the keyword key, or def.
func (s *settings) get(key, def string) string {
	if v, ok := s.one[key]; ok {
		return v
	}
	return def
}

// yes returns the value of the flag key, or def.
func (s *settings) yes(key string, def bool) bool {
	if v, ok := s.one[key]; ok {
		on, _ := sshconf.ParseBool(v)
		return on
	}
	return def
}

// number returns the value of the number key, or def.
func (s *settings) number(key string, def int) int {
	if n, err := strconv.Atoi(s.one[key]); err == nil {
		return n
	}
	return def
}

// time returns the value of the time key, or def.
func (s *settings) time(key string, def time.Duration) time.Duration {
	if d, ok := sshconf.ParseTime(s.one[key]); ok {
		return d
	}
	return def
}
