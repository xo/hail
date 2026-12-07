package ip

import (
	"io/fs"
	"path"
)

// netnsDir is the folder where ip netns names the namespaces of the
// network, with a file for each.
const netnsDir = "/var/run/netns"

// printNetNSID writes the namespace of the link that a link sits on: its
// identifier in the JSON, and in the text its name when a file of netnsDir
// names it, or its identifier when not.
func (c *cmd) printNetNSID(o *out, id int32) {
	if o.json {
		o.add("link_netnsid", int64(id))
		return
	}
	switch name, ok := c.netnsName(id); {
	case id < 0:
		o.text(" link-netnsid unknown")
	case ok:
		o.text(" link-netns " + name)
	default:
		o.textf(" link-netnsid %d", id)
	}
}

// netnsName returns the name of the namespace with the identifier id. It
// reads the names once, and asks the kernel for the identifier of each.
func (c *cmd) netnsName(id int32) (string, bool) {
	if id < 0 {
		return "", false
	}
	if c.netns == nil {
		c.netns = c.readNetNS()
	}
	name, ok := c.netns[id]
	return name, ok
}

// readNetNS returns the names of the namespaces of netnsDir by their
// identifiers. A name that the kernel gives no identifier is left out,
// and so is a second name of the same identifier.
func (c *cmd) readNetNS() map[int32]string {
	m := map[int32]string{}
	if c.inv.FS == nil {
		return m
	}
	fsys, name, err := c.inv.Resolve(netnsDir)
	if err != nil {
		return m
	}
	entries, err := fs.ReadDir(fsys, name)
	if err != nil {
		return m
	}
	for _, e := range entries {
		if c.ctx.Err() != nil {
			break
		}
		f, err := c.inv.Open(path.Join(netnsDir, e.Name()))
		if err != nil {
			continue
		}
		id, err := c.nc.NSID(f)
		_ = f.Close()
		if err != nil || id < 0 {
			continue
		}
		if _, ok := m[id]; !ok {
			m[id] = e.Name()
		}
	}
	return m
}
