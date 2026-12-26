package nmap

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
)

// job says what a run does.
type job int

const (
	// scanPorts finds the hosts that are up, and scans their ports.
	scanPorts job = iota
	// findHosts only finds the hosts that are up (-sn).
	findHosts
	// listHosts only lists the targets (-sL).
	listHosts
)

// options holds what the command line asks for.
type options struct {
	job     job
	targets []string
	// listFile is the file of -iL. excluded and excludeFile hold the values
	// of --exclude and --excludefile.
	listFile              string
	excluded, excludeFile string
	six                   bool
	// noNames and allNames are -n and -R. allUp is -Pn.
	noNames, allNames bool
	allUp             bool

	// portList and noPorts hold the values of -p and --exclude-ports.
	portList, noPorts string
	portsGiven        bool
	fast              bool
	top               int
	inOrder           bool

	pace pace

	// files holds the names of the files of -oN, -oG and -oX by the letter.
	files     map[byte]string
	onlyOpen  bool
	reason    bool
	verbosity int
}

// templates holds the pace of -T0 to -T5. The manual of nmap gives the pauses
// of -T0 to -T2 and the times and the retries of -T4 and -T5. hail chose the
// other numbers.
var templates = [...]struct {
	name string
	pace pace
}{
	{"paranoid", pace{first: 15 * time.Second, least: 100 * time.Millisecond, most: 15 * time.Second, retries: 10, begin: 1, peak: 1, delay: 5 * time.Minute}},
	{"sneaky", pace{first: 15 * time.Second, least: 100 * time.Millisecond, most: 15 * time.Second, retries: 10, begin: 1, peak: 1, delay: 15 * time.Second}},
	{"polite", pace{first: time.Second, least: 100 * time.Millisecond, most: 10 * time.Second, retries: 10, begin: 1, peak: 1, delay: 400 * time.Millisecond}},
	{"normal", pace{first: time.Second, least: 200 * time.Millisecond, most: 5 * time.Second, retries: 10, begin: 32, peak: 500}},
	{"aggressive", pace{first: 500 * time.Millisecond, least: 100 * time.Millisecond, most: 1250 * time.Millisecond, retries: 6, begin: 64, peak: 1000}},
	{"insane", pace{first: 250 * time.Millisecond, least: 50 * time.Millisecond, most: 300 * time.Millisecond, retries: 2, begin: 128, peak: 2000, hostTime: 15 * time.Minute}},
}

// The reasons why hail lacks an option (D93).
const (
	needsRaw     = "it needs a raw socket. The scan of hail is -sT, which connects to each port"
	needsData    = "it needs the data files of Nmap, which have a license that hail cannot take"
	needsScripts = "hail has no scripts for a scan"
	hidesSource  = "it hides or forges where a scan comes from"
	ownPackets   = "the system makes the packets of a connection scan"
	otherSearch  = "hail finds hosts with an echo request and with connections to the ports 80 and 443. Give -Pn to scan each host"
	notThere     = ""
)

// lacking holds the options of nmap that hail does not have, with the reason.
// The names have no dash.
var lacking = map[string]string{
	"sS": needsRaw, "sA": needsRaw, "sW": needsRaw, "sM": needsRaw, "sN": needsRaw, "sF": needsRaw, "sX": needsRaw,
	"sY": needsRaw, "sZ": needsRaw, "sO": needsRaw, "scanflags": needsRaw, "traceroute": needsRaw + ". Use the applet mtr for the way to a host",
	"sU": "hail scans TCP only",
	"sV": needsData, "O": needsData, "A": needsData,
	"version-intensity": needsData, "version-light": needsData, "version-all": needsData, "version-trace": needsData,
	"allports": needsData, "osscan-limit": needsData, "osscan-guess": needsData, "fuzzy": needsData, "max-os-tries": needsData,
	"datadir": needsData, "servicedb": needsData, "versiondb": needsData, "port-ratio": needsData,
	"sC": needsScripts, "script": needsScripts, "script-args": needsScripts, "script-args-file": needsScripts,
	"script-trace": needsScripts, "script-updatedb": needsScripts, "script-help": needsScripts, "script-timeout": needsScripts,
	"D": hidesSource, "S": hidesSource, "spoof-mac": hidesSource, "sI": hidesSource, "b": hidesSource, "f": hidesSource,
	"mtu": hidesSource, "badsum": hidesSource, "proxies": hidesSource, "proxy": hidesSource,
	"g": ownPackets, "source-port": ownPackets, "data": ownPackets, "data-string": ownPackets, "data-length": ownPackets,
	"ip-options": ownPackets, "ttl": ownPackets, "e": ownPackets,
	"4":  "a scan without -6 is for IPv4",
	"iR": "it scans hosts of other people at random",
	"PS": otherSearch, "PA": otherSearch, "PU": otherSearch, "PY": otherSearch, "PE": otherSearch, "PP": otherSearch,
	"PM": otherSearch, "PO": otherSearch, "PR": otherSearch, "disable-arp-ping": otherSearch, "discovery-ignore-rst": otherSearch,
	"d": notThere, "oS": notThere, "resolve-all": notThere, "unique": notThere, "system-dns": notThere,
	"dns-servers": notThere, "min-hostgroup": notThere, "max-hostgroup": notThere, "min-parallelism": notThere,
	"min-rtt-timeout": notThere, "max-rtt-timeout": notThere, "initial-rtt-timeout": notThere, "max-scan-delay": notThere,
	"defeat-rst-ratelimit": notThere, "defeat-icmp-ratelimit": notThere, "nsock-engine": notThere,
	"stats-every": notThere, "packet-trace": notThere, "iflist": notThere, "append-output": notThere, "resume": notThere,
	"noninteractive": notThere, "stylesheet": notThere, "webxml": notThere, "no-stylesheet": notThere,
	"send-eth": notThere, "send-ip": notThere, "privileged": notThere, "unprivileged": notThere, "release-memory": notThere,
}

// usageError is an error of the command line, which points to --help.
type usageError string

func (e usageError) Error() string { return string(e) }

// errHelp and errVersion end the run after the help and the version.
var (
	errHelp    = errors.New("help")
	errVersion = errors.New("version")
)

// flagKind says whether an option takes a value.
type flagKind int

const (
	noValue flagKind = iota
	// needsValue takes the rest of the word, or the next word.
	needsValue
	// mayValue takes only the rest of the word.
	mayValue
)

// parser reads the command line. nmap reads it with getopt_long_only, where
// one dash can start a long name too, as in -oX and -Pn, and where the letter
// after -s or -P is a value. ox has no such form, so this parser reads the
// words itself, as the applets find and dig do.
type parser struct {
	options
	// template is the number of -T, and the other fields say which options
	// change the pace of the template.
	template int
	retries  int
	minRate  float64
	maxRate  float64
	delay    time.Duration
	hostTime time.Duration
	parallel int
	connect  bool
}

// option is one option that hail has.
type option struct {
	kind flagKind
	set  func(p *parser, name, value string) error
}

// setting returns an option without a value.
func setting(set func(p *parser)) option {
	return option{noValue, func(p *parser, _, _ string) error { set(p); return nil }}
}

// text returns an option that keeps its value.
func text(at func(p *parser) *string) option {
	return option{needsValue, func(p *parser, _, v string) error { *at(p) = v; return nil }}
}

// span returns an option that takes a time.
func span(at func(p *parser) *time.Duration) option {
	return option{needsValue, func(p *parser, name, v string) error {
		d, err := parseTime(v)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		*at(p) = d
		return nil
	}}
}

// rate returns an option that takes a number of probes in a second.
func rate(at func(p *parser) *float64) option {
	return option{needsValue, func(p *parser, name, v string) error {
		r, err := strconv.ParseFloat(v, 64)
		if err != nil || !(r >= leastRate && r <= mostRate) {
			return fmt.Errorf("%s: the rate must be a number of probes in a second, such as 100 or 0.5: %s", name, v)
		}
		*at(p) = r
		return nil
	}}
}

// The smallest and the largest rate that the engine counts with.
const (
	leastRate = 1e-5
	mostRate  = 1e8
)

// count returns an option that takes a whole number from lo to hi.
func count(lo, hi int, at func(p *parser) *int) option {
	return option{needsValue, func(p *parser, name, v string) error {
		n, err := strconv.Atoi(v)
		if err != nil || n < lo || n > hi {
			return fmt.Errorf("%s: the value must be a whole number from %d to %d: %s", name, lo, hi, v)
		}
		*at(p) = n
		return nil
	}}
}

// output returns the option for the files of the forms letters.
func output(letters string) option {
	return option{needsValue, func(p *parser, name, v string) error {
		if v == "" {
			return fmt.Errorf("%s: the name of the file is empty", name)
		}
		if len(letters) > 1 && v == "-" {
			return fmt.Errorf("%s: the standard output takes only one form", name)
		}
		if p.files == nil {
			p.files = make(map[byte]string)
		}
		for i := range len(letters) {
			c := letters[i]
			if _, ok := p.files[c]; ok {
				return fmt.Errorf("%s: the form -o%c has a file already", name, c)
			}
			p.files[c] = v
			if len(letters) > 1 {
				p.files[c] = v + endings[c]
			}
		}
		return nil
	}}
}

// endings holds the end of the name of each file of -oA.
var endings = map[byte]string{'N': ".nmap", 'G': ".gnmap", 'X': ".xml"}

// long returns the options with a long name.
func long() map[string]option {
	return map[string]option{
		"help":            {noValue, func(*parser, string, string) error { return errHelp }},
		"version":         {noValue, func(*parser, string, string) error { return errVersion }},
		"iL":              text(func(p *parser) *string { return &p.listFile }),
		"exclude":         text(func(p *parser) *string { return &p.excluded }),
		"excludefile":     text(func(p *parser) *string { return &p.excludeFile }),
		"exclude-ports":   text(func(p *parser) *string { return &p.noPorts }),
		"top-ports":       count(1, 65535, func(p *parser) *int { return &p.top }),
		"min-rate":        rate(func(p *parser) *float64 { return &p.minRate }),
		"max-rate":        rate(func(p *parser) *float64 { return &p.maxRate }),
		"max-retries":     count(0, math.MaxInt32, func(p *parser) *int { return &p.retries }),
		"host-timeout":    span(func(p *parser) *time.Duration { return &p.hostTime }),
		"scan-delay":      span(func(p *parser) *time.Duration { return &p.delay }),
		"max-parallelism": count(1, math.MaxInt32, func(p *parser) *int { return &p.parallel }),
		"open":            setting(func(p *parser) { p.onlyOpen = true }),
		"reason":          setting(func(p *parser) { p.reason = true }),
		"oN":              output("N"),
		"oG":              output("G"),
		"oX":              output("X"),
		"oA":              output("NGX"),
	}
}

// short returns the options of one letter.
func short() map[byte]option {
	return map[byte]option{
		'h': {noValue, func(*parser, string, string) error { return errHelp }},
		'V': {noValue, func(*parser, string, string) error { return errVersion }},
		'6': setting(func(p *parser) { p.six = true }),
		'n': setting(func(p *parser) { p.noNames, p.allNames = true, false }),
		'R': setting(func(p *parser) { p.allNames, p.noNames = true, false }),
		'F': setting(func(p *parser) { p.fast = true }),
		'r': setting(func(p *parser) { p.inOrder = true }),
		'v': {mayValue, (*parser).verbose},
		'p': {needsValue, func(p *parser, _, v string) error {
			if p.portsGiven {
				return errors.New("-p can come only once. Put a comma between the ports, as in -p 22,80")
			}
			p.portList, p.portsGiven = v, true
			return nil
		}},
		's': {needsValue, (*parser).scanType},
		'P': {needsValue, (*parser).search},
		'T': {needsValue, (*parser).timing},
		'o': {needsValue, func(_ *parser, _, v string) error {
			return usageError(fmt.Sprintf("unknown form of output -o%s. The forms are -oN, -oG, -oX and -oA, with a space before the name of the file", v))
		}},
		'i': {needsValue, func(_ *parser, _, v string) error {
			return usageError(fmt.Sprintf("unknown option -i%s. -iL reads targets from a file, with a space before its name", v))
		}},
	}
}

// verbose reads -v, -vv and -v2.
func (p *parser) verbose(_, v string) error {
	if n, err := strconv.ParseUint(v, 10, 8); err == nil {
		p.verbosity = int(n)
		return nil
	}
	if strings.Trim(v, "v") != "" {
		return usageError("-v takes a number, as in -v2, or more letters v: " + v)
	}
	p.verbosity += 1 + len(v)
	return nil
}

// scanType reads the letters after -s.
func (p *parser) scanType(_, v string) error {
	for _, c := range v {
		switch c {
		case 'T':
			p.connect = true
		case 'n':
			if p.job != listHosts {
				p.job = findHosts
			}
		case 'L':
			p.job = listHosts
		default:
			return lacks("s"+string(c), "-s"+string(c))
		}
	}
	if v == "" {
		return usageError("-s needs a letter. The scans are -sT, -sn and -sL")
	}
	return nil
}

// search reads what comes after -P.
func (p *parser) search(_, v string) error {
	if v != "n" {
		name := "P"
		if v != "" {
			name = "P" + v[:1]
		}
		return lacks(name, "-P"+v)
	}
	p.allUp = true
	return nil
}

// timing reads the value of -T.
func (p *parser) timing(_, v string) error {
	for i, t := range templates {
		if v == strconv.Itoa(i) || strings.EqualFold(v, t.name) {
			p.template = i
			return nil
		}
	}
	return errors.New("-T takes a number from 0 to 5, or one of the words paranoid, sneaky, polite, normal, aggressive and insane: " + v)
}

// lacks returns the error of an option that hail does not have. name is its
// name in lacking, and given is what the user gave.
func lacks(name, given string) error {
	given = applet.SafeText(given)
	why, ok := lacking[name]
	switch {
	case !ok:
		return usageError("unknown option " + given)
	case why == notThere:
		return fmt.Errorf("the option %s is not in hail", given)
	}
	return fmt.Errorf("the option %s is not in hail: %s", given, why)
}

// parse reads the words args.
func parse(args []string) (*options, error) {
	p := &parser{template: 3, retries: -1, delay: -1, hostTime: -1}
	longs, shorts := long(), short()
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			p.targets = append(p.targets, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			p.targets = append(p.targets, a)
			continue
		}
		// next gives the word after this one as the value of the option.
		next := func(name string) (string, error) {
			if i++; i >= len(args) {
				return "", usageError("the option " + name + " needs a value")
			}
			return args[i], nil
		}
		name, value, given := strings.Cut(strings.TrimPrefix(a[1:], "-"), "=")
		if key, ok, err := longName(longs, name, a[1] == '-'); err != nil {
			return nil, err
		} else if ok {
			o, shown := longs[key], a[:strings.IndexByte(a, key[0])]+key
			switch {
			case o.kind == noValue && given:
				return nil, usageError("the option " + shown + " takes no value")
			case o.kind == needsValue && !given:
				if value, err = next(shown); err != nil {
					return nil, err
				}
			}
			if err := o.set(p, shown, value); err != nil {
				return nil, err
			}
			continue
		}
		if a[1] == '-' {
			return nil, lacks(name, "--"+name)
		}
		if _, ok := lacking[name]; ok && len(name) > 1 {
			return nil, lacks(name, "-"+name)
		}
		if err := p.letters(shorts, a[1:], next); err != nil {
			return nil, err
		}
	}
	return p.finish()
}

// longName finds the option with the long name name, or with an abbreviation
// of it after two dashes.
func longName(longs map[string]option, name string, two bool) (string, bool, error) {
	if _, ok := longs[name]; ok {
		return name, true, nil
	}
	if _, ok := lacking[name]; ok || !two || len(name) < 2 {
		return "", false, nil
	}
	var found []string
	for n := range longs {
		if strings.HasPrefix(n, name) {
			found = append(found, n)
		}
	}
	for n := range lacking {
		if len(n) > 2 && strings.HasPrefix(n, name) {
			found = append(found, n)
		}
	}
	switch len(found) {
	case 0:
		return "", false, nil
	case 1:
		if _, ok := longs[found[0]]; !ok {
			return "", false, lacks(found[0], "--"+found[0])
		}
		return found[0], true, nil
	}
	slices.Sort(found)
	return "", false, usageError(fmt.Sprintf("the option --%s can be --%s", name, strings.Join(found, " or --")))
}

// letters reads a word of options of one letter.
func (p *parser) letters(shorts map[byte]option, word string, next func(string) (string, error)) error {
	for j := 0; j < len(word); j++ {
		c := word[j]
		o, ok := shorts[c]
		if !ok {
			return lacks(string(c), "-"+string(c))
		}
		name, value := "-"+string(c), ""
		if o.kind != noValue {
			value = word[j+1:]
			j = len(word)
		}
		if o.kind == needsValue && value == "" {
			var err error
			if value, err = next(name); err != nil {
				return err
			}
		}
		if err := o.set(p, name, value); err != nil {
			return err
		}
	}
	return nil
}

// finish checks that the options fit together, and sets the pace.
func (p *parser) finish() (*options, error) {
	switch {
	case p.connect && p.job != scanPorts:
		return nil, errors.New("-sn and -sL scan no ports, so they cannot come with -sT")
	case p.job != scanPorts && (p.portsGiven || p.fast || p.top > 0):
		return nil, errors.New("-sn and -sL scan no ports, so they cannot come with -p, -F or --top-ports")
	case p.portsGiven && p.fast:
		return nil, errors.New("-F and -p cannot come together. --top-ports takes the most common ports of -p")
	case p.maxRate > 0 && p.minRate > p.maxRate:
		return nil, errors.New("the rate of --min-rate is above the rate of --max-rate")
	}
	stdout := 0
	for _, name := range p.files {
		if name == "-" {
			stdout++
		}
	}
	if stdout > 1 {
		return nil, errors.New("the standard output takes only one form")
	}
	t := templates[p.template].pace
	if p.retries >= 0 {
		t.retries = p.retries
	}
	if p.delay >= 0 {
		t.delay = p.delay
	}
	if p.hostTime >= 0 {
		t.hostTime = p.hostTime
	}
	if p.parallel > 0 {
		t.begin, t.peak = min(t.begin, p.parallel), min(t.peak, p.parallel)
	}
	t.minRate, t.maxRate = p.minRate, p.maxRate
	p.pace = t
	return &p.options, nil
}

// parseTime reads a time in seconds, or with one of the units ms, s, m and h.
func parseTime(s string) (time.Duration, error) {
	num, unit := s, time.Second
	for _, u := range []struct {
		name string
		d    time.Duration
	}{{"ms", time.Millisecond}, {"s", time.Second}, {"m", time.Minute}, {"h", time.Hour}} {
		if n, ok := strings.CutSuffix(s, u.name); ok {
			num, unit = n, u.d
			break
		}
	}
	v, err := strconv.ParseFloat(num, 64)
	d := v * float64(unit)
	if err != nil || !(d >= 0 && d <= float64(maxTime)) {
		return 0, fmt.Errorf("the time must be a number of seconds, or end in ms, s, m or h: %s", s)
	}
	return time.Duration(d), nil
}

// maxTime is the longest time that an option takes.
const maxTime = 10 * 365 * 24 * time.Hour
