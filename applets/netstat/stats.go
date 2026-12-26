package netstat

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"strconv"
	"strings"
)

// histogram is one of the lists of the types of ICMP in a section.
type histogram int

// The kinds of a histogram.
const (
	histNone histogram = iota
	histIn
	histOut
)

// histTitles are the titles of the histograms.
var histTitles = [...]string{histIn: "ICMP input histogram:", histOut: "ICMP output histogram:"}

// counter says how to show a counter.
type counter struct {
	// text is the format of the counter.
	text string
	// hist is the histogram that the counter is in.
	hist histogram
	// zero says to show the counter also at 0.
	zero bool
	// hide says never to show it.
	hide bool
}

// counters are the counters that the reference shows with words, by section.
// The words are those of its output. A counter that is not here shows its
// name, when it is not 0.
var counters = map[string]map[string]counter{
	"Ip": {
		"DefaultTTL":      {hide: true},
		"InReceives":      {text: "%d total packets received", zero: true},
		"InHdrErrors":     {text: "%d with invalid headers"},
		"InAddrErrors":    {text: "%d with invalid addresses"},
		"ForwDatagrams":   {text: "%d forwarded", zero: true},
		"InUnknownProtos": {text: "%d with unknown protocol"},
		"InDiscards":      {text: "%d incoming packets discarded", zero: true},
		"InDelivers":      {text: "%d incoming packets delivered", zero: true},
		"OutRequests":     {text: "%d requests sent out", zero: true},
		"OutDiscards":     {text: "%d outgoing packets dropped"},
		"OutNoRoutes":     {text: "%d dropped because of missing route"},
		"ReasmTimeout":    {text: "%d fragments dropped after timeout"},
		"ReasmReqds":      {text: "%d reassemblies required"},
		"ReasmOKs":        {text: "%d packets reassembled ok"},
		"ReasmFails":      {text: "%d packet reassemblies failed"},
		"FragOKs":         {text: "%d outgoing packets fragmented ok"},
		"FragFails":       {text: "%d outgoing packets failed fragmentation"},
		"FragCreates":     {text: "%d fragments created"},
	},
	"Icmp": {
		"InMsgs":           {text: "%d ICMP messages received", zero: true},
		"InErrors":         {text: "%d input ICMP message failed", zero: true},
		"InDestUnreachs":   {text: "destination unreachable: %d", hist: histIn},
		"InTimeExcds":      {text: "timeout in transit: %d", hist: histIn},
		"InParmProbs":      {text: "wrong parameters: %d", hist: histIn},
		"InSrcQuenchs":     {text: "source quenches: %d", hist: histIn},
		"InRedirects":      {text: "redirects: %d", hist: histIn},
		"InEchos":          {text: "echo requests: %d", hist: histIn},
		"InEchoReps":       {text: "echo replies: %d", hist: histIn},
		"InTimestamps":     {text: "timestamp request: %d", hist: histIn},
		"InTimestampReps":  {text: "timestamp reply: %d", hist: histIn},
		"InAddrMasks":      {text: "address mask request: %d", hist: histIn},
		"InAddrMaskReps":   {text: "address mask replies: %d", hist: histIn},
		"OutMsgs":          {text: "%d ICMP messages sent", zero: true},
		"OutErrors":        {text: "%d ICMP messages failed", zero: true},
		"OutDestUnreachs":  {text: "destination unreachable: %d", hist: histOut},
		"OutTimeExcds":     {text: "time exceeded: %d", hist: histOut},
		"OutParmProbs":     {text: "wrong parameters: %d", hist: histOut},
		"OutSrcQuenchs":    {text: "source quench: %d", hist: histOut},
		"OutRedirects":     {text: "redirect: %d", hist: histOut},
		"OutEchos":         {text: "echo requests: %d", hist: histOut},
		"OutEchoReps":      {text: "echo replies: %d", hist: histOut},
		"OutTimestamps":    {text: "timestamp requests: %d", hist: histOut},
		"OutTimestampReps": {text: "timestamp replies: %d", hist: histOut},
		"OutAddrMasks":     {text: "address mask requests: %d", hist: histOut},
		"OutAddrMaskReps":  {text: "address mask replies: %d", hist: histOut},
	},
	"Tcp": {
		"RtoAlgorithm": {hide: true},
		"RtoMin":       {hide: true},
		"RtoMax":       {hide: true},
		"MaxConn":      {hide: true},
		"ActiveOpens":  {text: "%d active connection openings", zero: true},
		"PassiveOpens": {text: "%d passive connection openings", zero: true},
		"AttemptFails": {text: "%d failed connection attempts", zero: true},
		"EstabResets":  {text: "%d connection resets received", zero: true},
		"CurrEstab":    {text: "%d connections established", zero: true},
		"InSegs":       {text: "%d segments received", zero: true},
		"OutSegs":      {text: "%d segments sent out", zero: true},
		"RetransSegs":  {text: "%d segments retransmitted", zero: true},
		"InErrs":       {text: "%d bad segments received", zero: true},
		"OutRsts":      {text: "%d resets sent", zero: true},
	},
	"Udp": {
		"InDatagrams":  {text: "%d packets received", zero: true},
		"NoPorts":      {text: "%d packets to unknown port received", zero: true},
		"InErrors":     {text: "%d packet receive errors", zero: true},
		"OutDatagrams": {text: "%d packets sent", zero: true},
		"RcvbufErrors": {text: "%d receive buffer errors", zero: true},
		"SndbufErrors": {text: "%d send buffer errors", zero: true},
	},
	"TcpExt": {
		"SyncookiesSent":           {text: "%d SYN cookies sent"},
		"SyncookiesRecv":           {text: "%d SYN cookies received"},
		"SyncookiesFailed":         {text: "%d invalid SYN cookies received"},
		"EmbryonicRsts":            {text: "%d resets received for embryonic SYN_RECV sockets"},
		"PruneCalled":              {text: "%d packets pruned from receive queue because of socket buffer overrun"},
		"RcvPruned":                {text: "%d packets pruned from receive queue"},
		"OfoPruned":                {text: "%d packets dropped from out-of-order queue because of socket buffer overrun"},
		"OutOfWindowIcmps":         {text: "%d ICMP packets dropped because they were out-of-window"},
		"LockDroppedIcmps":         {text: "%d ICMP packets dropped because socket was locked"},
		"TW":                       {text: "%d TCP sockets finished time wait in fast timer"},
		"TWRecycled":               {text: "%d time wait sockets recycled by time stamp"},
		"PAWSActive":               {text: "%d active connections rejected because of time stamp"},
		"PAWSEstab":                {text: "%d packets rejected in established connections because of timestamp"},
		"DelayedACKs":              {text: "%d delayed acks sent"},
		"DelayedACKLocked":         {text: "%d delayed acks further delayed because of locked socket"},
		"DelayedACKLost":           {text: "Quick ack mode was activated %d times"},
		"ListenOverflows":          {text: "%d times the listen queue of a socket overflowed"},
		"ListenDrops":              {text: "%d SYNs to LISTEN sockets dropped"},
		"TCPHPHits":                {text: "%d packet headers predicted", zero: true},
		"TCPPureAcks":              {text: "%d acknowledgments not containing data payload received"},
		"TCPHPAcks":                {text: "%d predicted acknowledgments"},
		"TCPRenoRecovery":          {text: "%d times recovered from packet loss due to fast retransmit"},
		"TCPSACKReorder":           {text: "Detected reordering %d times using SACK"},
		"TCPRenoReorder":           {text: "Detected reordering %d times using reno fast retransmit"},
		"TCPTSReorder":             {text: "Detected reordering %d times using time stamp"},
		"TCPFullUndo":              {text: "%d congestion windows fully recovered without slow start"},
		"TCPPartialUndo":           {text: "%d congestion windows partially recovered using Hoe heuristic"},
		"TCPLossUndo":              {text: "%d congestion windows recovered without slow start after partial ack"},
		"TCPRenoFailures":          {text: "%d timeouts after reno fast retransmit"},
		"TCPLossFailures":          {text: "%d timeouts in loss state"},
		"TCPFastRetrans":           {text: "%d fast retransmits"},
		"TCPSlowStartRetrans":      {text: "%d retransmits in slow start"},
		"TCPRcvCollapsed":          {text: "%d packets collapsed in receive queue due to low socket buffer"},
		"TCPAbortOnData":           {text: "%d connections reset due to unexpected data"},
		"TCPAbortOnClose":          {text: "%d connections reset due to early user close"},
		"TCPAbortOnMemory":         {text: "%d connections aborted due to memory pressure"},
		"TCPAbortOnTimeout":        {text: "%d connections aborted due to timeout"},
		"TCPAbortOnLinger":         {text: "%d connections aborted after user close in linger timeout"},
		"TCPAbortFailed":           {text: "%d times unable to send RST due to no memory"},
		"TCPMemoryPressures":       {text: "TCP ran low on memory %d times"},
		"TCPPrequeued":             {text: "%d packets directly queued to recvmsg prequeue"},
		"TCPDirectCopyFromBacklog": {text: "%d bytes directly in process context from backlog"},
		"TCPHPHitsToUser":          {text: "%d packet headers predicted and directly queued to user"},
		"TCPForwardRetrans":        {text: "%d forward retransmits"},
		"TCPSchedulerFailed":       {text: "%d times receiver scheduled too late for direct processing"},
		"TCPFACKReorder":           {text: "Detected reordering %d times using FACK"},
		"TCPAbortOnSyn":            {text: "%d connections reset due to unexpected SYN"},
		"PAWSPassive":              {text: "%d passive connections rejected because of time stamp"},
	},
	"Ip6": {
		"InReceives":       {text: "%d total packets received", zero: true},
		"InHdrErrors":      {text: "%d with invalid headers"},
		"InTooBigErrors":   {text: "%d with packets too big"},
		"InNoRoutes":       {text: "%d incoming packets with no route"},
		"InAddrErrors":     {text: "%d with invalid addresses"},
		"InUnknownProtos":  {text: "%d with unknown protocol"},
		"InTruncatedPkts":  {text: "%d with truncated packets"},
		"InDiscards":       {text: "%d incoming packets discarded", zero: true},
		"InDelivers":       {text: "%d incoming packets delivered", zero: true},
		"OutForwDatagrams": {text: "%d forwarded", zero: true},
		"OutRequests":      {text: "%d requests sent out", zero: true},
		"OutDiscards":      {text: "%d outgoing packets dropped"},
		"OutNoRoutes":      {text: "%d dropped because of missing route"},
		"ReasmTimeout":     {text: "%d fragments dropped after timeout"},
		"ReasmReqds":       {text: "%d reassemblies required"},
		"ReasmOKs":         {text: "%d packets reassembled ok"},
		"ReasmFails":       {text: "%d packet reassemblies failed"},
		"FragOKs":          {text: "%d outgoing packets fragmented ok"},
		"FragFails":        {text: "%d outgoing packets failed fragmentation"},
		"FragCreates":      {text: "%d fragments created"},
		"InMcastPkts":      {text: "%d incoming multicast packets"},
		"OutMcastPkts":     {text: "%d outgoing multicast packets"},
	},
	"Icmp6": {
		"InMsgs":                    {text: "%d ICMP messages received", zero: true},
		"InErrors":                  {text: "%d input ICMP message failed", zero: true},
		"OutMsgs":                   {text: "%d ICMP messages sent", zero: true},
		"InDestUnreachs":            {text: "destination unreachable: %d", hist: histIn},
		"InPktTooBigs":              {text: "packets too big: %d", hist: histIn},
		"InTimeExcds":               {text: "received ICMPv6 time exceeded: %d", hist: histIn},
		"InParmProblems":            {text: "parameter problem: %d", hist: histIn},
		"InEchos":                   {text: "echo requests: %d", hist: histIn},
		"InEchoReplies":             {text: "echo replies: %d", hist: histIn},
		"InGroupMembQueries":        {text: "group member queries: %d", hist: histIn},
		"InGroupMembResponses":      {text: "group member responses: %d", hist: histIn},
		"InGroupMembReductions":     {text: "group member reductions: %d", hist: histIn},
		"InRouterSolicits":          {text: "router solicits: %d", hist: histIn},
		"InRouterAdvertisements":    {text: "router advertisement: %d", hist: histIn},
		"InNeighborSolicits":        {text: "neighbour solicits: %d", hist: histIn},
		"InNeighborAdvertisements":  {text: "neighbour advertisement: %d", hist: histIn},
		"InRedirects":               {text: "redirects: %d", hist: histIn},
		"OutDestUnreachs":           {text: "destination unreachable: %d", hist: histOut},
		"OutPktTooBigs":             {text: "packets too big: %d", hist: histOut},
		"OutTimeExcds":              {text: "sent ICMPv6 time exceeded: %d", hist: histOut},
		"OutParmProblems":           {text: "parameter problem: %d", hist: histOut},
		"OutEchos":                  {text: "echo requests: %d", hist: histOut},
		"OutEchoReplies":            {text: "echo replies: %d", hist: histOut},
		"OutGroupMembQueries":       {text: "group member queries: %d", hist: histOut},
		"OutGroupMembResponses":     {text: "group member responses: %d", hist: histOut},
		"OutGroupMembReductions":    {text: "group member reductions: %d", hist: histOut},
		"OutRouterSolicits":         {text: "router solicits: %d", hist: histOut},
		"OutNeighborSolicits":       {text: "neighbor solicits: %d", hist: histOut},
		"OutNeighborAdvertisements": {text: "neighbor advertisements: %d", hist: histOut},
		"OutRedirects":              {text: "redirects: %d", hist: histOut},
	},
	"Udp6": {
		"InDatagrams":  {text: "%d packets received", zero: true},
		"NoPorts":      {text: "%d packets to unknown port received", zero: true},
		"InErrors":     {text: "%d packet receive errors", zero: true},
		"OutDatagrams": {text: "%d packets sent", zero: true},
	},
	"Tcp6": {},
	"Sctp": {
		"CurrEstab":        {text: "%d Current Associations", zero: true},
		"ActiveEstabs":     {text: "%d Active Associations", zero: true},
		"PassiveEstabs":    {text: "%d Passive Associations", zero: true},
		"Aborteds":         {text: "%d Number of Aborteds ", zero: true},
		"Shutdowns":        {text: "%d Number of Graceful Terminations", zero: true},
		"OutOfBlues":       {text: "%d Number of Out of Blue packets", zero: true},
		"ChecksumErrors":   {text: "%d Number of Packets with invalid Checksum", zero: true},
		"OutCtrlChunks":    {text: "%d Number of control chunks sent", zero: true},
		"OutOrderChunks":   {text: "%d Number of ordered chunks sent", zero: true},
		"OutUnorderChunks": {text: "%d Number of Unordered chunks sent", zero: true},
		"InCtrlChunks":     {text: "%d Number of control chunks received", zero: true},
		"InOrderChunks":    {text: "%d Number of ordered chunks received", zero: true},
		"InUnorderChunks":  {text: "%d Number of Unordered chunks received", zero: true},
		"FragUsrMsgs":      {text: "%d Number of messages fragmented", zero: true},
		"ReasmUsrMsgs":     {text: "%d Number of messages reassembled ", zero: true},
		"OutSCTPPacks":     {text: "%d Number of SCTP packets sent", zero: true},
		"InSCTPPacks":      {text: "%d Number of SCTP packets received", zero: true},
	},
}

// sectionFlags are the letters of the options that ask for a section. A
// section that is not here always shows.
var sectionFlags = map[string]string{
	"Ip": "w", "Icmp": "w", "Tcp": "t", "TcpExt": "t", "Udp": "u", "Sctp": "S",
	"Ip6": "w", "Icmp6": "w", "Tcp6": "t", "Udp6": "u",
}

// statPrinter prints sections of counters.
type statPrinter struct {
	n *netstat
	// flags are the letters of the options that ask for a section, or "".
	flags string
	// section is the section that prints, and shown says that it does.
	section string
	shown   bool
	hist    histogram
	indent  int
}

// begin starts the section name.
func (p *statPrinter) begin(name string) {
	p.section = name
	f, known := sectionFlags[name]
	p.shown = !known || p.flags == "" || strings.Contains(p.flags, f)
	p.hist = histNone
	// A section that nobody knows keeps the indent of the last one.
	if _, ok := counters[name]; ok || p.indent == 0 {
		p.indent = 4
	}
	if !p.shown {
		return
	}
	_, _ = p.n.out.WriteString(cleanLink(name) + ":\n")
}

// counter prints the counter name of the section. full is the name to show
// when the counter has no words.
func (p *statPrinter) counter(name, full string, v uint64) {
	if !p.shown {
		return
	}
	c, ok := counters[p.section][name]
	switch {
	case c.hide:
		return
	case !ok:
		if v != 0 {
			fmt.Fprintf(p.n.out, "%*s%s: %d\n", p.indent, "", cleanLink(full), v)
		}
		return
	case c.hist != histNone && c.hist != p.hist:
		fmt.Fprintf(p.n.out, "%*s%s\n", p.indent, "", histTitles[c.hist])
		p.hist, p.indent = c.hist, 8
	}
	if c.hist == histNone && (v != 0 || c.zero) {
		p.indent = 4
	}
	if v != 0 || c.zero {
		fmt.Fprintf(p.n.out, "%*s"+c.text+"\n", p.indent, "", v)
	}
}

// parseCounter reads the number s as strtoull reads it: a negative number
// wraps, and one that is too large is the largest.
func parseCounter(s string) (uint64, bool) {
	digits, negative := strings.CutPrefix(s, "-")
	v, err := strconv.ParseUint(digits, 10, 64)
	switch {
	case errors.Is(err, strconv.ErrRange):
		return math.MaxUint64, true
	case err != nil:
		return 0, false
	case negative:
		return -v, true
	}
	return v, true
}

// statistics lists the counters of the protocols.
func (n *netstat) statistics() error {
	o := &n.o
	if o.unix || o.old != "" || o.inet && o.inet6 {
		var names []string
		for _, f := range []struct {
			on   bool
			name string
		}{{o.unix, "unix"}, {o.inet, "inet"}, {o.inet6, "inet6"}, {o.old != "", o.old}} {
			if f.on {
				names = append(names, f.name)
			}
		}
		// The reference writes this to the standard output.
		fmt.Fprintf(n.out, "netstat: No statistics support for specified address family: %s\n", strings.Join(names, ","))
		return &fatal{status: statusError}
	}
	p := &statPrinter{n: n}
	for k, letter := range map[string]string{"tcp": "t", "udp": "u", "udplite": "U", "sctp": "S", "raw": "w"} {
		if o.kinds[kindOf[k]] {
			p.flags += letter
		}
	}
	if o.inet6 {
		b, err := n.statFile("net/snmp6", true)
		if err != nil || b == nil {
			return err
		}
		p.names6(string(b))
		if b, err = n.statFile("net/snmp", true); err != nil || b == nil {
			return err
		}
		return p.pairs(string(b), "snmp", func(section string) bool { return section == "Tcp" })
	}
	for _, f := range []struct {
		name  string
		named bool
	}{{"snmp", true}, {"netstat", false}} {
		b, err := n.statFile("net/"+f.name, f.named)
		if err != nil {
			return err
		}
		if b == nil && f.named {
			return nil
		}
		if err := p.pairs(string(b), f.name, func(string) bool { return true }); err != nil {
			return err
		}
	}
	if p.flags != "" && !strings.Contains(p.flags, "S") {
		return nil
	}
	b, err := n.statFile("net/sctp/snmp", false)
	if err != nil || b == nil {
		return err
	}
	p.begin("Sctp")
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if v, ok := parseCounter(f[1]); ok {
			p.counter(strings.TrimPrefix(f[0], "Sctp"), f[0], v)
		}
	}
	return nil
}

// statFile returns the file name of /proc. A file that is not there gives nil,
// and with named a message, as in the reference, which then ends with the
// status 0.
func (n *netstat) statFile(name string, named bool) ([]byte, error) {
	b, err := n.procFile(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if named {
			n.warn("cannot open /proc/%s: No such file or directory", name)
		}
		return nil, nil
	case errors.Is(err, errors.ErrUnsupported):
		return nil, failure("-s: the system does not give the counters of the protocols in /proc")
	case err != nil:
		return nil, err
	case b == nil:
		b = []byte{}
	}
	return b, nil
}

// pairs reads the pairs of lines of /proc/net/snmp or /proc/net/netstat: a
// line with the names of the counters of a section, and a line with their
// values.
func (p *statPrinter) pairs(text, file string, want func(section string) bool) error {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i := 0; i+1 < len(lines); i += 2 {
		section, names, ok1 := strings.Cut(lines[i], ":")
		_, values, ok2 := strings.Cut(lines[i+1], ":")
		if !ok1 || !ok2 {
			p.n.warn("Problem while parsing /proc/net/%s", file)
			return nil
		}
		if !want(section) {
			continue
		}
		p.begin(section)
		nums := strings.Fields(values)
		for j, name := range strings.Fields(names) {
			if j == len(nums) {
				break
			}
			v, ok := parseCounter(nums[j])
			if !ok {
				break
			}
			p.counter(name, name, v)
		}
	}
	return nil
}

// names6 reads /proc/net/snmp6, whose lines hold a counter and its value. The
// name of a counter starts with its section, up to the 6.
func (p *statPrinter) names6(text string) {
	last := ""
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		v, ok := parseCounter(f[1])
		if !ok {
			continue
		}
		section, name := f[0], f[0]
		if i := strings.IndexByte(f[0], '6'); i >= 0 && i+1 < len(f[0]) {
			section, name = f[0][:i+1], f[0][i+1:]
		}
		if section != last {
			p.begin(section)
			last = section
		}
		p.counter(name, f[0], v)
	}
}
