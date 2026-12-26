package ss

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// cgroupRoot is the folder of the control groups of version 2.
const cgroupRoot = "/sys/fs/cgroup"

// maxCgroups bounds the folders that ss reads to find the names of control
// groups.
const maxCgroups = 1 << 16

// cgroups finds the control group of an ID. The ID is the number of the inode
// of the folder of the group.
type cgroups struct {
	inv   *applet.Invocation
	paths map[uint64]string
}

// path returns the path of the group with the ID id below the root of the
// groups.
func (c *cgroups) path(id uint64) string {
	if c.paths == nil {
		c.paths = make(map[uint64]string)
		c.walk()
	}
	if p, ok := c.paths[id]; ok {
		return cleanWord(p)
	}
	return fmt.Sprintf("unreachable:%x", id)
}

// walk reads the folders of the control groups.
func (c *cgroups) walk() {
	todo := []string{"/"}
	for n := 0; len(todo) > 0 && n < maxCgroups; n++ {
		dir := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		fsys, name, err := c.inv.Resolve(path.Join(cgroupRoot, dir))
		if err != nil {
			continue
		}
		info, err := fs.Stat(fsys, name)
		if err != nil {
			continue
		}
		if id, ok := inode(info); ok {
			c.paths[id] = dir
		}
		entries, err := fs.ReadDir(fsys, name)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				todo = append(todo, path.Join(dir, e.Name()))
			}
		}
	}
}

// inode returns the number of the inode of a file.
func inode(info fs.FileInfo) (uint64, bool) {
	st, ok := vfs.StatOf(info)
	if !ok {
		return 0, false
	}
	return st.Ino, true
}

// id returns the ID of the group whose folder is name: a path in the folder
// of the groups.
func (c *cgroups) id(name string) (uint64, error) {
	if !strings.HasPrefix(name, "/") {
		return 0, errors.New("Failed to get cgroup2 ID: No such file or directory")
	}
	if p := path.Clean(name); p != cgroupRoot && !strings.HasPrefix(p, cgroupRoot+"/") {
		return 0, errors.New("Invalid cgroup2 path")
	}
	info, err := c.inv.Stat(name)
	if err != nil {
		return 0, errors.New("Failed to get cgroup2 ID: " + applet.ErrorText(err))
	}
	id, ok := inode(info)
	if !ok {
		return 0, errors.New("Failed to get cgroup2 ID: the system gives no number of the folder")
	}
	return id, nil
}
