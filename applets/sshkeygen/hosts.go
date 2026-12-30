package sshkeygen

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/xo/hail/applets/internal/sshkey"
	"github.com/xo/hail/vfs"
)

// tempFile makes the file p with ten random characters at its end, which
// only the user can read. done is that of
// [applet.Invocation.OpenUnfinished].
func (k *keygen) tempFile(p string) (name string, f vfs.File, done func(), err error) {
	const chars = "abcdefghijklmnopqrstuvwxyzABCDEF"
	for range 100 {
		var b [10]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", nil, nil, fmt.Errorf("reading random bytes: %w", err)
		}
		for i := range b {
			b[i] = chars[b[i]&31]
		}
		name = p + "." + string(b[:])
		f, done, err = k.inv.OpenUnfinished(name, vfs.O_RDWR|vfs.O_CREATE|vfs.O_EXCL, 0o600)
		if err == nil || !errors.Is(err, fs.ErrExist) {
			return name, f, done, err
		}
	}
	return "", nil, nil, fs.ErrExist
}

// remove removes the file p when it is there.
func (k *keygen) remove(p string) {
	if fsys, name, err := k.inv.Resolve(p); err == nil {
		_ = vfs.Remove(fsys, name)
	}
}

// rename gives the file from the name to, in the same folder.
func (k *keygen) rename(from, to string) error {
	fsys, old, err := k.inv.Resolve(from)
	if err != nil {
		return err
	}
	_, name, err := k.inv.Resolve(to)
	if err != nil {
		return err
	}
	return vfs.Rename(fsys, old, name)
}

// link gives the file from the second name to, in the same folder.
func (k *keygen) link(from, to string) error {
	fsys, old, err := k.inv.Resolve(from)
	if err != nil {
		return err
	}
	_, name, err := k.inv.Resolve(to)
	if err != nil {
		return err
	}
	return vfs.Link(fsys, old, name)
}

// hosts is the state of a run over known_hosts.
type hosts struct {
	k    *keygen
	name string
	out  *bufio.Writer
	// unhashed says that the file had names that were not hashed.
	unhashed bool
	// found says that the host was found, and invalid that a line is
	// wrong.
	found, invalid bool
}

// knownHosts finds, removes or hashes the names in known_hosts.
func (k *keygen) knownHosts() error {
	if !k.haveFile {
		k.file, k.haveFile = sshkey.Home(k.inv)+"/.ssh/known_hosts", true
	}
	fi, err := k.inv.Stat(k.file)
	if err != nil {
		return k.fatalf("Cannot stat %s: %s", k.file, sshkey.ErrorText(err))
	}
	h := &hosts{k: k, out: bufio.NewWriter(k.inv.Stdout)}
	if k.hostName != nil {
		h.name = *k.hostName
	}
	change := !k.findHost
	tmp := ""
	var file vfs.File
	var done func()
	if change {
		if tmp, file, done, err = k.tempFile(k.file); err != nil {
			return k.fatalf("mkstemp: %s", sshkey.ErrorText(err))
		}
		defer done()
		// The file goes to its place with a rename, and removing it is
		// then no error.
		defer k.remove(tmp)
		defer func() { _ = file.Close() }()
		_ = k.chmod(tmp, fi.Mode()&0o644)
		h.out = bufio.NewWriter(file)
	}
	if err := h.scan(); err != nil {
		if k.ctx.Err() != nil {
			return err
		}
		return k.fatalf("do_known_hosts: hostkeys_foreach: %s", sshkey.ErrorText(err))
	}
	if err := h.out.Flush(); err != nil {
		return fmt.Errorf("writing the output: %w", err)
	}
	if h.invalid {
		k.log.Errorf("%s is not a valid known_hosts file.", k.file)
		if change {
			k.log.Errorf("Not replacing existing known_hosts file because of errors")
		}
		return status(1)
	}
	if k.deleteHost && !h.found {
		k.log.Errorf("Host %s not found in %s", h.name, k.file)
	} else if change {
		if err := file.Close(); err != nil {
			return fmt.Errorf("writing the file: %w", err)
		}
		return h.replace(tmp, done)
	}
	if k.findHost && !h.found {
		return status(1)
	}
	return nil
}

// replace keeps the file as FILE.old and puts the file tmp in its place. It
// calls done after that.
func (h *hosts) replace(tmp string, done func()) error {
	k := h.k
	old := k.file + ".old"
	k.remove(old)
	if k.exists(old) {
		return k.fatalf("unlink %.100s: %s", old, "Operation not permitted")
	}
	if err := k.link(k.file, old); err != nil {
		return k.fatalf("link %.100s to %.100s: %s", k.file, old, sshkey.ErrorText(err))
	}
	err := k.rename(tmp, k.file)
	done()
	if err != nil {
		k.log.Errorf("rename\"%s\" to \"%s\": %s", tmp, k.file, sshkey.ErrorText(err))
		k.remove(old)
		return status(1)
	}
	if err := k.printf("%s updated.\nOriginal contents retained as %s\n", k.file, old); err != nil {
		return err
	}
	if h.unhashed {
		k.log.Errorf("WARNING: %s contains unhashed entries", old)
		k.log.Errorf("Delete this file to ensure privacy of hostnames")
	}
	return nil
}

// scan reads known_hosts and writes the lines that stay, or those of the
// host.
func (h *hosts) scan() error {
	k := h.k
	f, err := k.inv.Open(k.file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	q := sshkey.HostQuery{
		Host: strings.ToLower(h.name), OnlyMatched: k.findHost, ParseKey: k.fingerprint, Name: k.file, Log: k.log,
	}
	act := h.findDelete
	if k.hashHosts && !k.findHost {
		act = h.hash
	}
	err = sshkey.ReadKnownHosts(f, q, func(l *sshkey.HostLine) error {
		if err := k.ctx.Err(); err != nil {
			return err
		}
		return act(l)
	})
	return err
}

// line writes a line as it is.
func (h *hosts) line(l *sshkey.HostLine) error {
	return h.write(l.Text + "\n")
}

// write writes s to the output.
func (h *hosts) write(s string) error {
	if _, err := io.WriteString(h.out, s); err != nil {
		return fmt.Errorf("writing the output: %w", err)
	}
	return nil
}

// bad notes a line that is wrong.
func (h *hosts) bad(l *sshkey.HostLine) {
	h.invalid = true
	h.k.log.Errorf("%s:%d: invalid line", h.k.file, l.Number)
}

// hash writes the line l with its names hashed, a line for each name.
func (h *hosts) hash(l *sshkey.HostLine) error {
	switch l.Status {
	case sshkey.LineInvalid:
		h.bad(l)
		return h.line(l)
	case sshkey.LineComment:
		return h.line(l)
	}
	wild := strings.ContainsAny(l.Hosts, "*?!")
	if strings.HasPrefix(l.Hosts, "|") || wild || l.Marker != sshkey.MarkNone {
		if wild && !h.k.findHost {
			h.k.log.Errorf("%s:%d: ignoring host name with wildcard: %.64s", h.k.file, l.Number, l.Hosts)
		}
		return h.line(l)
	}
	for name := range strings.SplitSeq(l.Hosts, ",") {
		if name == "" {
			break
		}
		s, err := sshkey.HashHost(strings.ToLower(name))
		if err != nil {
			return err
		}
		if err := h.write(s + " " + l.KeyText + "\n"); err != nil {
			return err
		}
		h.unhashed = true
	}
	return nil
}

// findDelete shows a line of the host, or leaves it out of the new file.
func (h *hosts) findDelete(l *sshkey.HostLine) error {
	k := h.k
	if l.Status != sshkey.LineMatched {
		if !k.deleteHost || k.findHost {
			return nil
		}
		if l.Status == sshkey.LineInvalid {
			h.bad(l)
		}
		return h.line(l)
	}
	if k.deleteHost {
		if l.Marker != sshkey.MarkNone {
			return h.line(l)
		}
		h.found = true
		if k.quiet {
			return nil
		}
		return k.printf("# Host %s found: line %d\n", h.name, l.Number)
	}
	h.found = true
	if !k.quiet {
		mark := map[sshkey.Marker]string{sshkey.MarkCA: "CA", sshkey.MarkRevoked: "REVOKED"}[l.Marker]
		if err := h.write(fmt.Sprintf("# Host %s found: line %d %s\n", h.name, l.Number, mark)); err != nil {
			return err
		}
	}
	switch {
	case k.hashHosts:
		return h.hash(l)
	case k.fingerprint:
		fp := sshkey.Fingerprint(l.Key, k.hash)
		if k.babble {
			fp = sshkey.BubbleBabble(l.Key)
		}
		text := h.name + " " + sshkey.TypeName(l.Key) + " " + fp
		if l.Comment != "" {
			text += " " + l.Comment
		}
		return h.write(sshkey.Printable(k.inv, text+"\n") + k.art(l.Key))
	}
	return h.line(l)
}
