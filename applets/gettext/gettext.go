// Package gettext holds the applets gettext and ngettext, which follow the
// programs of GNU gettext-runtime 1.0 (D47, D51, W327). They write the
// translation of a message from a catalog, a file whose name ends in .mo.
//
// The applets read the catalog on their own, and find it as the C library
// finds it: through TEXTDOMAIN, TEXTDOMAINDIR, LANGUAGE, and the locale. A few
// things differ from GNU:
//
//   - A locale does not have to be on the system. GNU gives no translation for
//     a locale that is not there.
//   - The applets do not read the file locale.alias, and they do not use the
//     messages of a catalog that depend on the system.
//   - A catalog in a character set of East Asia gives no translation, except
//     when it is in UTF-8.
//   - Outside of UTF-8, a letter of Greek or Cyrillic becomes "?". GNU writes
//     Latin letters for it.
package gettext

import (
	"context"
	"io"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/ox"
)

// Gettext is the applet gettext.
var Gettext = &applet.Command{Name: "gettext", Run: runGettext}

// Ngettext is the applet ngettext.
var Ngettext = &applet.Command{Name: "ngettext", Run: runNgettext}

// noCount is the number that stands for a count that is not a number.
const noCount = 99

// options holds the flags of both applets.
type options struct {
	domain, msgContext string

	escapes, noNewline, echo bool
	// stops is true for gettext, whose messages can have the escape \c.
	stops bool
}

// commonFlags returns the flags that both applets have.
func commonFlags(o *options) *ox.FlagSet {
	return ox.Flags().
		String("domain", "take the messages of TEXTDOMAIN", ox.Short("d"), ox.Spec("TEXTDOMAIN"), ox.Bind(&o.domain)).
		String("context", "take the message with the context CONTEXT", ox.Short("c"), ox.Spec("CONTEXT"), ox.Bind(&o.msgContext)).
		Bool("e", `read escapes such as \n and \t in the messages`, ox.Short("e"), ox.ShortOnly(), ox.Bind(&o.escapes)).
		Bool("E", "do nothing", ox.Short("E"), ox.ShortOnly())
}

// runGettext runs gettext.
func runGettext(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{domain: inv.Env.Get("TEXTDOMAIN"), stops: true}
	args, res, ok := inv.Parse(applet.Spec{
		Usage:         "write the translation of a message",
		Operands:      "[[TEXTDOMAIN] MSGID | -s [MSGID]...]",
		HelpShort:     "h",
		VersionShort:  "V",
		StopAtOperand: true,
		Flags: commonFlags(o).
			Bool("n", "write no newline at the end of the output of -s", ox.Short("n"), ox.ShortOnly(), ox.Bind(&o.noNewline)).
			Bool("s", "write the translation of each MSGID, as echo writes its arguments", ox.Short("s"), ox.ShortOnly(), ox.Bind(&o.echo)),
	})
	if !ok {
		return res
	}
	if !o.echo {
		switch len(args) {
		case 0:
			return fail(inv, "missing arguments")
		case 1:
		case 2:
			o.domain, args = args[0], args[1:]
		default:
			return fail(inv, "too many arguments")
		}
	}
	c := newCatalogs(ctx, inv, o)
	var out strings.Builder
	newline := o.echo && !o.noNewline
	for i, id := range args {
		if i > 0 {
			out.WriteByte(' ')
		}
		var stop bool
		if id, stop = o.text(id); stop {
			newline = false
		}
		if s, ok := c.find(id, 0, false); ok {
			id = s
		}
		out.WriteString(id)
	}
	if newline {
		out.WriteByte('\n')
	}
	return write(ctx, inv, out.String())
}

// runNgettext runs ngettext.
func runNgettext(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{domain: inv.Env.Get("TEXTDOMAIN")}
	args, res, ok := inv.Parse(applet.Spec{
		Usage:         "write the translation of a message that depends on a number",
		Operands:      "[TEXTDOMAIN] MSGID MSGID-PLURAL COUNT",
		HelpShort:     "h",
		VersionShort:  "V",
		StopAtOperand: true,
		Flags:         commonFlags(o),
	})
	if !ok {
		return res
	}
	switch {
	case len(args) < 3:
		return fail(inv, "missing arguments")
	case len(args) == 4:
		o.domain, args = args[0], args[1:]
	case len(args) > 4:
		return fail(inv, "too many arguments")
	}
	n, err := strconv.ParseUint(args[2], 10, 64)
	if err != nil {
		n = noCount
	}
	id, _ := o.text(args[0])
	text, _ := o.text(args[1])
	if n == 1 {
		text = id
	}
	if s, ok := newCatalogs(ctx, inv, o).find(id, n, true); ok {
		text = s
	}
	return write(ctx, inv, text)
}

// fail writes the message msg. GNU writes it without the line that points to
// --help.
func fail(inv *applet.Invocation, msg string) applet.Result {
	_, _ = io.WriteString(inv.Stderr, inv.Name()+": "+quotestyle.Message(inv, "%s", msg)+"\n")
	return applet.Exit(1)
}

// write writes the output s.
func write(ctx context.Context, inv *applet.Invocation, s string) applet.Result {
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	if _, err := io.WriteString(inv.Stdout, s); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// text returns the message s with its escapes read, when -e asks for it. stop
// is true when s has \c, which leaves out the newline at the end of the
// output.
func (o *options) text(s string) (text string, stop bool) {
	if !o.escapes || !strings.Contains(s, `\`) {
		return s, false
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b = append(b, s[i])
			continue
		}
		i++
		if j := strings.IndexByte(`abfnrtv\`, s[i]); j >= 0 {
			b = append(b, "\a\b\f\n\r\t\v\\"[j])
			continue
		}
		switch c := s[i]; {
		case c == 'c' && o.stops:
			stop = true
		case c >= '0' && c <= '7':
			end := i + 1
			v := c - '0'
			for end < len(s) && end < i+3 && s[end] >= '0' && s[end] <= '7' {
				v = v<<3 | (s[end] - '0')
				end++
			}
			i = end - 1
			b = append(b, v)
		default:
			b = append(b, '\\', c)
		}
	}
	// A message of C ends at a NUL.
	text, _, _ = strings.Cut(string(b), "\x00")
	return text, stop
}
