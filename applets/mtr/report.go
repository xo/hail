package mtr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// quietView is a view that writes nothing while the run goes on.
type quietView struct{}

func (quietView) sent(int, uint16)           {}
func (quietView) answered(int, uint16, bool) {}
func (quietView) update()                    {}

// version is the version of mtr that the reports name.
const version = "0.96"

// reportView writes a report at the end.
type reportView struct {
	quietView
	t *tracer
}

// finish writes the report.
func (v *reportView) finish() {
	switch v.t.o.output {
	case outJSON:
		v.t.writeJSON()
	case outXML:
		v.t.writeXML()
	case outCSV:
		v.t.writeCSV()
	default:
		v.t.writeReport()
	}
}

// narrow is the width of the names of a report without -w.
const narrow = 25

// narrowInfo is the width of the point, the field of -y and the name in such
// a report.
const narrowInfo = narrow + 5

// writeReport writes the report for a person.
func (t *tracer) writeReport() {
	fs := orderOf(t.o.order)
	n := t.count()
	host, name := narrow+2, narrow
	if t.o.wide {
		host = len(t.local)
		for i := t.o.first - 1; i < n; i++ {
			host = max(host, len(t.name(t.hops[i].addr)))
		}
		name = host
		if t.o.info != noInfo {
			host += infos[t.o.info].width
			name++
		}
	}
	t.printf("HOST: %-*.*s%s\n", host, host, t.local, header(fs))
	for i := t.o.first - 1; i < n; i++ {
		h := &t.hops[i]
		lead := fmt.Sprintf(".|-- %-*.*s", name, name, t.name(h.addr))
		if t.o.info != noInfo {
			lead = fmt.Sprintf(". %s%-*.*s", t.infoCell(h.addr), name, name, t.name(h.addr))
			if !t.o.wide {
				lead = fmt.Sprintf("%-*.*s", narrowInfo, narrowInfo, lead)
			}
		}
		t.printf("%3d%s%s\n", i+1, lead, h.row(fs))
		for _, a := range h.addrs {
			switch {
			case a == h.addr:
			case t.o.info != noInfo:
				t.printf("     %s%s\n", t.infoCell(a), t.name(a))
			default:
				t.printf("        %s\n", t.name(a))
			}
		}
	}
}

// size returns the size of a packet as the reports write it.
func (o *options) sizeText() string {
	if o.size < 0 {
		return fmt.Sprintf("rand(%d-%d)", minSize, -o.size)
	}
	return strconv.Itoa(o.size)
}

// patternText returns the byte of a packet as the reports write it.
func (o *options) patternText() string {
	if o.pattern < 0 {
		return "rand(0x00-FF)"
	}
	return fmt.Sprintf("0x%02X", o.pattern)
}

// quote returns s as a string of JSON.
func quote(s string) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if e.Encode(s) != nil {
		return `""`
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// jsonNumber returns v with five digits, and with a point.
func jsonNumber(v float64) string {
	s := strconv.FormatFloat(v, 'g', 5, 64)
	if !strings.ContainsAny(s, ".e") {
		s += ".0"
	}
	return s
}

// writeJSON writes the report in JSON.
func (t *tracer) writeJSON() {
	t.printf("{\n    \"report\": {\n        \"mtr\": {\n")
	t.printf("            \"src\": %s,\n", quote(t.local))
	t.printf("            \"dst\": %s,\n", quote(t.host))
	t.printf("            \"tos\": %d,\n", t.o.tos)
	t.printf("            \"tests\": %d,\n", t.o.cycles)
	t.printf("            \"psize\": %s,\n", quote(t.o.sizeText()))
	t.printf("            \"bitpattern\": %s\n        },\n        \"hubs\": [", quote(t.o.patternText()))
	first, n := t.o.first-1, t.count()
	for i := first; i < n; i++ {
		h := &t.hops[i]
		if i > first {
			t.printf(",")
		}
		t.printf("\n            {\n                \"count\": %d,\n                \"host\": %s", i+1, quote(t.name(h.addr)))
		if t.o.showsInfo() {
			t.printf(",\n                \"ASN\": %s", quote(t.infoText(h.addr)))
		}
		for _, f := range orderOf(t.o.order) {
			var v string
			switch {
			case f.key == ' ':
				continue
			case f.count != nil:
				v = strconv.Itoa(f.count(h))
			case f.time != nil:
				v = jsonNumber(f.time(h) / 1000)
			default:
				v = jsonNumber(float64(h.loss()) / 1000)
			}
			t.printf(",\n                %s: %s", quote(f.title), v)
		}
		t.printf("\n            }")
	}
	if n > first {
		t.printf("\n        ")
	}
	t.printf("]\n    }\n}\n")
}

// xmlText holds the characters that XML writes as entities.
var xmlText = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

// writeXML writes the report in XML.
func (t *tracer) writeXML() {
	t.printf("<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n")
	t.printf("<MTR SRC=\"%s\" DST=\"%s\" TOS=\"0x%X\" PSIZE=\"%s\" BITPATTERN=\"%s\" TESTS=\"%d\">\n",
		xmlText.Replace(t.local), xmlText.Replace(t.host), t.o.tos, t.o.sizeText(), t.o.patternText(), t.o.cycles)
	for i := t.o.first - 1; i < t.count(); i++ {
		h := &t.hops[i]
		t.printf("    <HUB COUNT=\"%d\" HOST=\"%s\">\n", i+1, xmlText.Replace(t.name(h.addr)))
		for _, f := range orderOf(t.o.order) {
			if f.key == ' ' {
				continue
			}
			title := strings.TrimSuffix(f.title, "%")
			t.printf("        <%s>%s</%s>\n", title, h.plain(f, 1), title)
		}
		t.printf("    </HUB>\n")
	}
	t.printf("</MTR>\n")
}

// plain returns the value of h for the field f without spaces. A time has
// digits digits after the point.
func (h *hop) plain(f field, digits int) string {
	switch {
	case f.count != nil:
		return strconv.Itoa(f.count(h))
	case f.time != nil:
		return strconv.FormatFloat(f.time(h)/1000, 'f', digits, 64)
	}
	return strconv.FormatFloat(float64(h.loss())/1000, 'f', digits, 64) + "%"
}

// csvText returns s as a value of CSV.
func csvText(s string) string {
	if strings.ContainsAny(s, ",\"") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

// writeCSV writes the report in lines with commas. The empty field is the
// number of the requests with no answer, as in mtr.
func (t *tracer) writeCSV() {
	fs := orderOf(t.o.order)
	t.printf("Mtr_Version,Start_Time,Status,Host,Hop,Ip,")
	if t.o.showsInfo() {
		t.printf("Asn,")
	}
	for _, f := range fs {
		title := f.title
		if f.key == ' ' {
			title = " "
		}
		t.printf("%s,", title)
	}
	t.printf("\n")
	for i := t.o.first - 1; i < t.count(); i++ {
		h := &t.hops[i]
		t.printf("MTR.%s,%d,OK,%s,%d,%s", version, t.started.Unix(), csvText(t.host), i+1, csvText(t.name(h.addr)))
		if t.o.showsInfo() {
			t.printf(",%s", csvText(t.infoText(h.addr)))
		}
		for _, f := range fs {
			if f.key == ' ' {
				t.printf(",%d", h.lost())
				continue
			}
			t.printf(",%s", strings.TrimSuffix(h.plain(f, 2), "%"))
		}
		t.printf("\n")
	}
}

// rawView writes a line for each request and each answer.
type rawView struct {
	quietView
	t *tracer
	// named holds the routers whose names it wrote.
	named map[int]bool
}

func (v *rawView) sent(hop int, seq uint16) {
	v.t.printf("x %d %d\n", hop, seq)
}

func (v *rawView) answered(hop int, seq uint16, first bool) {
	h := &v.t.hops[hop]
	if first {
		v.t.printf("h %d %s\n", hop, h.addr)
	}
	if !v.t.o.numeric && !v.named[hop] {
		if name := v.t.names.get(h.addr); name != "" {
			v.named[hop] = true
			v.t.printf("d %d %s\n", hop, name)
		}
	}
	v.t.printf("p %d %d %d\n", hop, int64(h.last), seq)
}

func (v *rawView) finish() {}

// splitView writes a line for each router that changed.
type splitView struct {
	quietView
	t     *tracer
	lines []string
}

// answered writes the lines that changed.
func (v *splitView) answered(int, uint16, bool) { v.write() }

// finish writes the lines whose names came late.
func (v *splitView) finish() { v.write() }

// write writes the lines that changed since the last call.
func (v *splitView) write() {
	first := v.t.o.first - 1
	for i := first; i < v.t.count(); i++ {
		h := &v.t.hops[i]
		line := fmt.Sprintf("%d ???", i+1)
		if h.addr.IsValid() {
			name := v.t.name(h.addr)
			if v.t.o.both {
				if name = v.t.names.get(h.addr); name == "" || v.t.o.numeric {
					name = h.addr.String()
				}
				name += " " + h.addr.String()
			}
			line = fmt.Sprintf("%d %s %d %d %d %d %d %d", i+1, name, h.loss()/1000, h.received, h.sent,
				int(h.best/1000), int(h.mean/1000), int(h.worst/1000))
		}
		for len(v.lines) <= i-first {
			v.lines = append(v.lines, "")
		}
		if v.lines[i-first] != line {
			v.lines[i-first] = line
			v.t.printf("%s\n", line)
		}
	}
}
