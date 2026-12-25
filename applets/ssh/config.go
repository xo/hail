package ssh

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshconf"
	"github.com/xo/hail/applets/internal/sshkey"
	"github.com/xo/hail/vfs"
)

// kind is the form of the value of a keyword of ssh_config.
type kind int

// The forms of a value.
const (
	// known is a keyword that the applet reads and does not act on.
	known   kind = iota
	flag         // yes or no
	word         // one word
	raw          // the rest of the line, a command
	port         // a port
	number       // a number that is not negative
	length       // a time
	level        // a level of the log
	many         // words that add to those of the lines before
	rest         // words of one line, where the first line wins
	local        // the specification of -L
	remote       // the specification of -R
	dynamic      // the specification of -D
)

// keyword describes a keyword of ssh_config.
type keyword struct {
	kind kind
	// words holds the values that a keyword takes besides yes and no, or
	// the only values of a keyword of the kind word.
	words []string
}

// keywords holds the keywords of ssh_config of OpenSSH 10.6, in lower case.
var keywords = map[string]keyword{
	"addkeystoagent": {kind: known}, "addressfamily": {kind: word, words: []string{"any", "inet", "inet6"}},
	"batchmode": {kind: flag}, "bindaddress": {kind: word}, "bindinterface": {kind: known},
	"canonicaldomains": {kind: known}, "canonicalizefallbacklocal": {kind: known},
	"canonicalizehostname": {kind: known}, "canonicalizemaxdots": {kind: known},
	"canonicalizepermittedcnames": {kind: known}, "casignaturealgorithms": {kind: known},
	"certificatefile": {kind: many}, "challengeresponseauthentication": {kind: flag},
	"channeltimeout": {kind: known}, "checkhostip": {kind: known}, "ciphers": {kind: word},
	"clearallforwardings": {kind: flag}, "compression": {kind: known}, "connectionattempts": {kind: number},
	"connecttimeout": {kind: length}, "controlmaster": {kind: known}, "controlpath": {kind: known},
	"controlpersist": {kind: known}, "dynamicforward": {kind: dynamic}, "enableescapecommandline": {kind: known},
	"enablesshkeysign": {kind: known}, "escapechar": {kind: known}, "exitonforwardfailure": {kind: flag},
	"fingerprinthash": {kind: known}, "forkafterauthentication": {kind: flag},
	"forwardagent": {kind: word}, "forwardx11": {kind: flag}, "forwardx11timeout": {kind: known},
	"forwardx11trusted": {kind: known}, "gatewayports": {kind: flag}, "globalknownhostsfile": {kind: rest},
	"gssapiauthentication": {kind: known}, "gssapidelegatecredentials": {kind: known},
	"hashknownhosts": {kind: flag}, "hostbasedacceptedalgorithms": {kind: known},
	"hostbasedauthentication": {kind: known}, "hostkeyalgorithms": {kind: word}, "hostkeyalias": {kind: word},
	"hostname": {kind: word}, "identitiesonly": {kind: flag}, "identityagent": {kind: word},
	"identityfile": {kind: many}, "ignoreunknown": {kind: word}, "ipqos": {kind: known},
	"kbdinteractiveauthentication": {kind: flag}, "kbdinteractivedevices": {kind: known},
	"kexalgorithms": {kind: word}, "knownhostscommand": {kind: known}, "localcommand": {kind: raw},
	"localforward": {kind: local}, "loglevel": {kind: level}, "logverbose": {kind: known}, "macs": {kind: word},
	"nohostauthenticationforlocalhost": {kind: known}, "numberofpasswordprompts": {kind: number},
	"obscurekeystroketiming": {kind: known}, "passwordauthentication": {kind: flag},
	"permitlocalcommand": {kind: flag}, "permitremoteopen": {kind: rest}, "pkcs11provider": {kind: known},
	"port": {kind: port}, "preferredauthentications": {kind: word}, "proxycommand": {kind: raw},
	"proxyjump": {kind: word}, "proxyusefdpass": {kind: known}, "pubkeyacceptedalgorithms": {kind: word},
	"pubkeyacceptedkeytypes": {kind: word},
	"pubkeyauthentication":   {kind: word, words: []string{"yes", "true", "no", "false", "unbound", "host-bound"}},
	"refuseconnection":       {kind: word},
	"rekeylimit":             {kind: known}, "remotecommand": {kind: raw}, "remoteforward": {kind: remote},
	"requesttty":      {kind: word, words: []string{"yes", "true", "no", "false", "force", "auto"}},
	"requiredrsasize": {kind: number}, "revokedhostkeys": {kind: word}, "securitykeyprovider": {kind: known},
	"sendenv": {kind: many}, "serveralivecountmax": {kind: number}, "serveraliveinterval": {kind: length},
	"sessiontype": {kind: word, words: []string{"none", "subsystem", "default"}}, "setenv": {kind: many},
	"stdinnull": {kind: flag}, "streamlocalbindmask": {kind: known}, "streamlocalbindunlink": {kind: flag},
	"stricthostkeychecking": {kind: word, words: []string{"yes", "true", "no", "false", "ask", "off", "accept-new"}},
	"syslogfacility":        {kind: known}, "tag": {kind: known}, "tcpkeepalive": {kind: known}, "tunnel": {kind: known},
	"tunneldevice": {kind: known}, "updatehostkeys": {kind: known}, "user": {kind: word},
	"userknownhostsfile": {kind: rest}, "verifyhostkeydns": {kind: known}, "versionaddendum": {kind: known},
	"visualhostkey": {kind: known}, "warnweakcrypto": {kind: known}, "xauthlocation": {kind: known},
}

// aliases holds the old names of keywords.
var aliases = map[string]string{
	"pubkeyacceptedkeytypes":          "pubkeyacceptedalgorithms",
	"challengeresponseauthentication": "kbdinteractiveauthentication",
}

// deprecated holds keywords of old releases, which OpenSSH takes and does
// not act on.
var deprecated = []string{
	"protocol", "cipher", "compressionlevel", "fallbacktorsh", "globalknownhostsfile2", "rhostsauthentication",
	"rhostsrsaauthentication", "rsaauthentication", "useprivilegedport", "userknownhostsfile2", "useroaming",
	"usersh", "useblacklistedkeys", "afstokenpassing", "kerberosauthentication", "kerberostgtpassing",
	"gssapitrustdns", "gssapikeyexchange", "gssapirenewalforcesrekey", "gssapiserveridentity",
	"smartcarddevice", "dsaauthentication", "tisauthentication", "skeyauthentication",
}

// levels holds the levels of the log.
var levels = []string{"quiet", "fatal", "error", "info", "verbose", "debug", "debug1", "debug2", "debug3"}

// The defaults of the files of the user and of the system.
const (
	systemConfig = "/etc/ssh/ssh_config"
	systemDir    = "/etc/ssh"
)

// config holds the configuration of one connection. The first value of a
// keyword wins, as in OpenSSH.
type config struct {
	inv *applet.Invocation
	// home and me are the home directory and the name of the user, from
	// the database of users, as in OpenSSH.
	home, me string
	uid      int
	// host is the name of the command line.
	host string
	// included counts the files that Include read.
	included int
	// path is the file of -F, or "".
	path string
	// literalUser is true when the command line gives the user as it is, so
	// that %h in it is no token.
	literalUser bool

	one map[string]string
	all map[string][]string

	local, remote []sshconf.Forward
	// final is true in the second pass over the files, for Match final,
	// and wantsFinal after the first pass when a line asks for it.
	final, wantsFinal bool
	// bad counts the wrong lines of the file.
	bad int
}

// newConfig returns the configuration of a connection to host.
func newConfig(inv *applet.Invocation, host string) (*config, error) {
	c := &config{inv: inv, host: host, uid: -1, one: map[string]string{}, all: map[string][]string{}}
	if inv.Host.Users != nil {
		ids, err := inv.Host.Users.IDs()
		if errors.Is(err, errors.ErrUnsupported) {
			// Windows has no database of users.
			c.home, c.me = sshkey.Home(inv), sshkey.Login(inv)
			return c, nil
		}
		if err != nil {
			return nil, err
		}
		u, err := inv.Host.Users.LookupUser("", ids.UID, true)
		if err != nil {
			return nil, fmt.Errorf("No user exists for uid %d", ids.UID) //nolint:staticcheck // the text of OpenSSH
		}
		c.home, c.me, c.uid = u.Home, u.Name, ids.UID
	}
	return c, nil
}

// get returns the value of the keyword key, or def.
func (c *config) get(key, def string) string {
	if v, ok := c.one[key]; ok {
		return v
	}
	return def
}

// yes returns the value of the flag key, or def.
func (c *config) yes(key string, def bool) bool {
	if v, ok := c.one[key]; ok {
		on, _ := sshconf.ParseBool(v)
		return on
	}
	return def
}

// number returns the value of the number key, or def.
func (c *config) number(key string, def int) int {
	if v, ok := c.one[key]; ok {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// time returns the value of the time key, or 0.
func (c *config) time(key string) time.Duration {
	d, _ := sshconf.ParseTime(c.one[key])
	return d
}

// set gives key the value v unless a line before gave it one.
func (c *config) set(key, v string) {
	if _, ok := c.one[key]; !ok {
		c.one[key] = v
	}
}

// setUser sets the name of the user as the command line gives it.
func (c *config) setUser(name string) {
	if _, ok := c.one["user"]; !ok {
		c.one["user"], c.literalUser = name, true
	}
}

// replace gives key the value v, for a flag whose last use wins.
func (c *config) replace(key, v string) {
	c.one[key] = v
}

// add adds the values vs to those of key.
func (c *config) add(key string, vs ...string) {
	for _, v := range vs {
		if !slices.Contains(c.all[key], v) {
			c.all[key] = append(c.all[key], v)
		}
	}
}

// configError is the error of a wrong line. Its text is the whole message.
type configError struct {
	text string
}

func (e *configError) Error() string {
	return e.text
}

func badLine(format string, args ...any) error {
	return &configError{fmt.Sprintf(format, args...)}
}

// option reads the value of an option -o.
func (c *config) option(ctx context.Context, text string) error {
	l, ok := sshconf.ParseLine(text)
	if !ok {
		return nil
	}
	l.File = "command-line"
	active := true
	return c.line(ctx, &l, &active, false, 0)
}

// line acts on the line l. active says whether the lines apply now, and a
// line Host or Match changes it.
func (c *config) line(ctx context.Context, l *sshconf.Line, active *bool, user bool, depth int) error {
	key := l.Key()
	if a, ok := aliases[key]; ok {
		key = a
	}
	k, ok := keywords[key]
	if !ok && key != "host" && key != "match" && key != "include" {
		if slices.Contains(deprecated, key) || sshconf.MatchList(key, strings.ToLower(c.get("ignoreunknown", ""))) == sshconf.Matched {
			return nil
		}
		return badLine("%s: line %d: Bad configuration option: %s", l.File, l.Num, key)
	}
	if l.Err != nil {
		return badLine("%s line %d: invalid quotes", l.File, l.Num)
	}
	if len(l.Args) == 0 || l.Args[0] == "" {
		return badLine("%s line %d: no argument after keyword \"%s\"", l.File, l.Num, key)
	}
	switch key {
	case "host":
		*active = sshconf.MatchWords(c.host, l.Args) == sshconf.Matched
		return nil
	case "match":
		on, err := c.match(ctx, l)
		*active = on
		return err
	case "include":
		return c.include(ctx, l, *active, user, depth)
	}
	v := l.Args[0]
	extra := len(l.Args) > 1
	bad := func() error {
		return badLine("%s line %d: unsupported option \"%s\".", l.File, l.Num, v)
	}
	var fw sshconf.Forward
	switch k.kind {
	case known, raw, many, rest:
		extra = false
	case flag:
		if _, ok := sshconf.ParseBool(v); !ok {
			return bad()
		}
	case word:
		if k.words != nil && !slices.Contains(k.words, strings.ToLower(v)) {
			return bad()
		}
		if err := checkAlgorithms(key, v); err != nil {
			return badLine("%s line %d: %s", l.File, l.Num, err)
		}
	case port:
		if _, ok := sshconf.ParsePort(v); !ok {
			return badLine("%s line %d: Bad port '%s'.", l.File, l.Num, v)
		}
	case number:
		if n, err := strconv.ParseUint(v, 10, 31); err != nil || n > 1<<20 {
			return badLine("%s line %d: integer value %s.", l.File, l.Num, v)
		}
	case length:
		if v == "none" {
			v = "0"
		}
		if _, ok := sshconf.ParseTime(v); !ok {
			return badLine("%s line %d: invalid time value.", l.File, l.Num)
		}
	case level:
		if !slices.Contains(levels, strings.ToLower(v)) {
			return badLine("%s line %d: unsupported log level '%s'", l.File, l.Num, v)
		}
	case local, remote, dynamic:
		spec := v
		if extra && k.kind != dynamic {
			spec += ":" + l.Args[1]
			extra = len(l.Args) > 2
		}
		if fw, ok = sshconf.ParseForward(spec, k.kind == dynamic, k.kind == remote); !ok {
			return badLine("%s line %d: Bad forwarding specification.", l.File, l.Num)
		}
	}
	if extra {
		return badLine("%s line %d: keyword %s extra arguments at end of line", l.File, l.Num, key)
	}
	if !*active {
		return nil
	}
	switch k.kind {
	case raw:
		c.setProxy(key, l.Raw)
	case many:
		c.add(key, l.Args...)
	case rest:
		if _, ok := c.all[key]; !ok {
			c.add(key, l.Args...)
		}
	case local, dynamic:
		c.addForward(&c.local, fw)
	case remote:
		c.addForward(&c.remote, fw)
	default:
		c.setProxy(key, v)
	}
	return nil
}

// addForward adds fw to list, once.
func (c *config) addForward(list *[]sshconf.Forward, fw sshconf.Forward) {
	if !slices.Contains(*list, fw) {
		*list = append(*list, fw)
	}
}

// setProxy sets key as set does. The first of ProxyCommand and ProxyJump
// wins over the other.
func (c *config) setProxy(key, v string) {
	switch key {
	case "proxycommand":
		if _, ok := c.one["proxyjump"]; ok {
			return
		}
	case "proxyjump":
		if _, ok := c.one["proxycommand"]; ok {
			return
		}
	}
	c.set(key, v)
}

// algorithmKeys holds the keywords whose value is a list of algorithms.
var algorithmKeys = map[string]sshconf.AlgorithmKind{
	"ciphers": sshconf.Ciphers, "macs": sshconf.MACs, "kexalgorithms": sshconf.KeyExchanges,
	"hostkeyalgorithms": sshconf.HostKeys, "pubkeyacceptedalgorithms": sshconf.PublicKeys,
}

// checkAlgorithms refuses a list of algorithms that leaves none, so that a
// wrong list never gives the default one.
func checkAlgorithms(key, v string) error {
	k, ok := algorithmKeys[key]
	if !ok || len(sshconf.Algorithms(k, v)) > 0 {
		return nil
	}
	return fmt.Errorf("no algorithm of '%s' is supported", v)
}

// match decides a line Match.
func (c *config) match(ctx context.Context, l *sshconf.Line) (bool, error) {
	crit, ok := sshconf.Criteria(l.Args)
	if !ok {
		return false, badLine("%s line %d: Bad Match condition", l.File, l.Num)
	}
	host := c.hostname()
	result := true
	for _, cr := range crit {
		name, neg := strings.CutPrefix(cr[0], "!")
		var hit bool
		switch name {
		case "all":
			if len(crit) > 1 && (len(crit) != 2 || crit[0][0] != "final" && crit[0][0] != "canonical") {
				return false, badLine("%s line %d: 'all' cannot be combined with other Match attributes", l.File, l.Num)
			}
			hit = true
		case "final", "canonical":
			c.wantsFinal = c.wantsFinal || name == "final"
			hit = c.final
		case "host":
			hit = sshconf.MatchList(host, strings.ToLower(cr[1])) == sshconf.Matched
		case "originalhost":
			hit = sshconf.MatchList(strings.ToLower(c.host), strings.ToLower(cr[1])) == sshconf.Matched
		case "user":
			hit = sshconf.MatchList(c.get("user", c.me), cr[1]) == sshconf.Matched
		case "localuser":
			hit = sshconf.MatchList(c.me, cr[1]) == sshconf.Matched
		case "exec":
			// OpenSSH does not run the command when the result is known.
			if result {
				hit = c.matchExec(ctx, c.expand(cr[1], c.tokens(host)))
			}
		default:
			return false, badLine("%s line %d: Unsupported Match attribute %s", l.File, l.Num, name)
		}
		result = result && hit != neg
	}
	return result, nil
}

// matchExec runs the command of Match exec with the shell of the user, and
// reports whether its status is 0.
func (c *config) matchExec(ctx context.Context, command string) bool {
	if c.inv.Runner == nil {
		return false
	}
	child := *c.inv
	child.Stdin, child.Stdout = strings.NewReader(""), c.inv.Stderr
	res, err := c.inv.Runner.Run(ctx, &child, []string{shellOf(c.inv), "-c", command})
	return err == nil && res.Status == 0
}

// shellOf returns the shell that runs a command of the configuration:
// $SHELL, or /bin/sh.
func shellOf(inv *applet.Invocation) string {
	if s := inv.Env.Get("SHELL"); s != "" {
		return s
	}
	return "/bin/sh"
}

// include reads the files of a line Include. A file that is not there is
// not an error.
func (c *config) include(ctx context.Context, l *sshconf.Line, active, user bool, depth int) error {
	if depth >= sshconf.MaxDepth {
		return badLine("%s line %d: Too many recursive configuration includes", l.File, l.Num)
	}
	dir := systemDir
	if user {
		dir = c.home + "/.ssh"
	}
	for _, p := range l.Args {
		p, err := c.tilde(p)
		if err != nil {
			return badLine("%s line %d: %s", l.File, l.Num, err)
		}
		names, err := sshconf.Glob(c.inv, dir, p)
		if err != nil {
			return badLine("%s line %d: %s", l.File, l.Num, err)
		}
		for _, n := range names {
			if c.included++; c.included > sshconf.MaxIncludes {
				return badLine("%s line %d: Too many files of Include", l.File, l.Num)
			}
			if err := c.read(ctx, n, active, user, false, depth+1); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// read reads the file at the path p. Wrong lines go to the standard error,
// and the result is then a *configError. check asks for the check of the
// owner and the mode, for the default file of the user.
func (c *config) read(ctx context.Context, p string, active, user, check bool, depth int) error {
	data, err := sshconf.ReadFile(c.inv, p, sshconf.MaxFile)
	if err != nil {
		return err
	}
	if check {
		if fi, err := c.inv.Stat(p); err == nil {
			st, ok := vfs.StatOf(fi)
			if ok && st.UID != 0 && st.UID != c.uid || fi.Mode().IsRegular() && fi.Mode().Perm()&0o022 != 0 && !hostWindows {
				return badLine("Bad owner or permissions on %s", p)
			}
		}
	}
	bad := 0
	for _, l := range sshconf.Lines(p, data) {
		err := c.line(ctx, &l, &active, user, depth)
		var ce *configError
		switch {
		case err == nil:
		case errors.As(err, &ce):
			fmt.Fprintf(c.inv.Stderr, "%s\r\n", ce.text)
			bad++
		default:
			return err
		}
	}
	if bad > 0 {
		return badLine("%s: terminating, %d bad configuration options", p, bad)
	}
	return nil
}

// readFiles reads the file of -F, or the file of the user and then the file
// of the system. file is "" without -F.
func (c *config) readFiles(ctx context.Context, file string) error {
	c.path = file
	pass := func() error {
		if strings.EqualFold(file, "none") {
			return nil
		}
		if file != "" {
			err := c.read(ctx, file, true, true, false, 0)
			var pe *fs.PathError
			if errors.As(err, &pe) {
				return badLine("Can't open user config file %s: %s", file, applet.ErrorText(err))
			}
			return err
		}
		if err := c.read(ctx, c.home+"/.ssh/config", true, true, true, 0); isConfig(err) {
			return err
		}
		if err := c.read(ctx, systemConfig, true, false, false, 0); isConfig(err) {
			return err
		}
		return nil
	}
	if err := pass(); err != nil || !c.wantsFinal {
		return err
	}
	c.final = true
	return pass()
}

// isConfig reports whether err is the error of a wrong file, and not of a
// file that is not there.
func isConfig(err error) bool {
	var ce *configError
	return errors.As(err, &ce)
}

// tilde replaces "~" and "~user" at the start of the path p.
func (c *config) tilde(p string) (string, error) {
	if !strings.HasPrefix(p, "~") {
		return p, nil
	}
	name, tail, _ := strings.Cut(p[1:], "/")
	home := c.home
	if name != "" {
		if c.inv.Host.Users == nil {
			return "", fmt.Errorf("No such user %s", name) //nolint:staticcheck // the text of OpenSSH
		}
		u, err := c.inv.Host.Users.LookupUser(name, 0, false)
		if err != nil {
			return "", fmt.Errorf("No such user %s", name) //nolint:staticcheck // the text of OpenSSH
		}
		home = u.Home
	}
	return path.Join(home, tail), nil
}

// tokens returns the values of the tokens of a command or of a path, such
// as %h. host is the real name of the host.
func (c *config) tokens(host string) map[byte]string {
	name := ""
	if s := c.inv.Host.System; s != nil {
		if u, err := s.Uname(); err == nil {
			name = u.Nodename
		}
	}
	short, _, _ := strings.Cut(name, ".")
	p := c.get("port", "22")
	return map[byte]string{
		'h': host, 'n': c.host, 'p': p, 'r': c.get("user", c.me), 'u': c.me, 'd': c.home,
		'i': strconv.Itoa(c.uid), 'l': name, 'L': short, 'j': c.get("proxyjump", ""),
		'k': c.get("hostkeyalias", c.host),
	}
}

// hostname returns the name of the server to connect to, in lower case. A %h
// in HostName is the name of the command line.
func (c *config) hostname() string {
	name, ok := c.one["hostname"]
	if !ok {
		return strings.ToLower(c.host)
	}
	return strings.ToLower(c.expand(name, map[byte]string{'h': c.host}))
}

// userTokens returns the tokens of the keyword User. It has no %r, which is
// the user.
func (c *config) userTokens() map[byte]string {
	t := c.tokens(c.hostname())
	delete(t, 'r')
	return t
}

// expand replaces the tokens of s. A token that tokens lacks stays.
func (c *config) expand(s string, tokens map[byte]string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		v, ok := tokens[s[i]]
		switch {
		case s[i] == '%':
			b.WriteByte('%')
		case ok:
			b.WriteString(v)
		default:
			b.WriteString(s[i-1 : i+1])
		}
	}
	return b.String()
}

// file returns the path that the value v of a keyword names: with its
// tokens, its ${NAME} of the environment and its "~" replaced.
func (c *config) file(v, host string) (string, error) {
	v, err := c.environ(c.expand(v, c.tokens(host)))
	if err != nil {
		return "", err
	}
	return c.tilde(v)
}

// environ replaces each ${NAME} in v with the variable NAME of the
// environment.
func (c *config) environ(v string) (string, error) {
	for {
		i := strings.Index(v, "${")
		if i < 0 {
			break
		}
		j := strings.IndexByte(v[i:], '}')
		if j < 0 {
			return "", fmt.Errorf("%s: invalid environment variable", v)
		}
		val, ok := c.inv.Env.Lookup(v[i+2 : i+j])
		if !ok || strings.Contains(val, "${") {
			return "", fmt.Errorf("env var %s has no value", v[i+2:i+j])
		}
		v = v[:i] + val + v[i+j+1:]
	}
	return v, nil
}
