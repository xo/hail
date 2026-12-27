//go:build !tinygo && !js && !wasip1

package git

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/go-git/go-git/v6/config"
	formatcfg "github.com/go-git/go-git/v6/plumbing/format/config"
)

// configEdit is a change of the text b of a file of the configuration, whose
// settings are list. b is nil when the file does not exist. It returns the
// new text and the settings that the new text must have.
type configEdit func(b []byte, list []setting) ([]byte, []setting, error)

// inOrder makes the changes one after the other.
func inOrder(edits ...configEdit) configEdit {
	return func(b []byte, list []setting) ([]byte, []setting, error) {
		var err error
		for _, e := range edits {
			if b, list, err = e(b, list); err != nil {
				return nil, nil, err
			}
		}
		return b, list, nil
	}
}

// changeConfig makes the changes in the file config of the repository r.
func (g *git) changeConfig(r *repo, edits ...configEdit) error {
	return g.changeFile(r.common+"/config", inOrder(edits...))
}

// setTo gives the setting n the values, in their order. A setting whose
// value does not change stays as it is.
func setTo(n settingName, values ...string) configEdit {
	return func(b []byte, list []setting) ([]byte, []setting, error) {
		var old []string
		for _, s := range list {
			if s.name() == n.full {
				old = append(old, s.value)
			}
		}
		same := 0
		for same < min(len(old), len(values)) && old[same] == values[same] {
			same++
		}
		drop := len(old) - len(values)
		if drop > 0 {
			// the ones that go are those before the values that stay at the end
			end := 0
			for end < len(values)-same && old[len(old)-1-end] == values[len(values)-1-end] {
				end++
			}
			var edits []configEdit
			for i := same; i < len(values)-end; i++ {
				if values[i] == old[i] {
					continue
				}
				edits = append(edits, (&configChange{settingName: n, value: values[i], match: nth(i)}).apply)
			}
			first := len(values) - end
			for range drop {
				edits = append(edits, (&configChange{settingName: n, unset: true, match: nth(first)}).apply)
			}
			return inOrder(edits...)(b, list)
		}
		var edits []configEdit
		for i := same; i < len(values); i++ {
			c := &configChange{settingName: n, value: values[i], add: i >= len(old)}
			if !c.add {
				if values[i] == old[i] {
					continue
				}
				c.match = nth(i)
			}
			edits = append(edits, c.apply)
		}
		return inOrder(edits...)(b, list)
	}
}

// nth chooses the value with the number n of a setting, which starts at 0.
func nth(n int) func(string) bool {
	i := -1
	return func(string) bool {
		i++
		return i == n
	}
}

// sectionOf returns the name of the section of the setting s, with the part
// that has no case in lower case.
func sectionOf(s *setting) string {
	n := s.name()
	return n[:strings.LastIndexByte(n, '.')]
}

// dropSection removes each section with the name, as in "branch.main", with
// its settings and the comments between them. A comment on a line of its own
// after the last setting stays, because it can be about the next section.
func dropSection(name string) configEdit {
	return func(b []byte, list []setting) ([]byte, []setting, error) {
		marks, err := scanConfig(b)
		if err != nil {
			return nil, nil, err
		}
		var edits []edit
		for i := 0; i < len(marks); i++ {
			if marks[i].kind != markHeader || marks[i].name != name {
				continue
			}
			last, end := i, i+1
			for ; end < len(marks) && marks[end].kind != markHeader; end++ {
				if marks[end].kind == markEntry {
					last = end
				}
			}
			e := edit{from: lineStart(b, marks[i].from), to: nextLine(b, marks[last].to)}
			if next := end; next == last+1 || next == last+2 && marks[last+1].from < e.to {
				// no comment follows, so the empty lines go too
				e.to = len(b)
				if next < len(marks) {
					e.to = lineStart(b, marks[next].from)
				}
			}
			edits = append(edits, e)
			i = end - 1
		}
		want := slices.DeleteFunc(slices.Clone(list), func(s setting) bool { return sectionOf(&s) == name })
		return replace(b, edits), want, nil
	}
}

// renameSection gives each section with the name the one of n.
func renameSection(name string, n settingName) configEdit {
	return func(b []byte, list []setting) ([]byte, []setting, error) {
		marks, err := scanConfig(b)
		if err != nil {
			return nil, nil, err
		}
		var edits []edit
		for _, m := range marks {
			if m.kind == markHeader && m.name == name {
				edits = append(edits, edit{m.from, m.to, n.header()})
			}
		}
		want := slices.Clone(list)
		for i := range want {
			if sectionOf(&want[i]) == name {
				want[i].section, want[i].sub = n.section, n.sub
			}
		}
		return replace(b, edits), want, nil
	}
}

// inSection returns the name of a setting in a section with a second name.
func inSection(section, sub, key string) settingName {
	n := settingName{section: section, sub: sub, key: key}
	s := setting{section: section, sub: sub, key: key}
	n.full = s.name()
	return n
}

// group holds the values of one setting.
type group struct {
	settingName
	values []string
}

// groups returns the settings of raw, in their order.
func groups(raw *formatcfg.Config) []group {
	var list []group
	at := map[string]int{}
	add := func(section, sub string, opts formatcfg.Options) {
		for _, o := range opts {
			n := inSection(section, sub, o.Key)
			i, ok := at[n.full]
			if !ok {
				i = len(list)
				at[n.full] = i
				list = append(list, group{settingName: n})
			}
			list[i].values = append(list[i].values, o.Value)
		}
	}
	for _, s := range raw.Sections {
		add(s.Name, "", s.Options)
		for _, sub := range s.Subsections {
			add(s.Name, sub.Name, sub.Options)
		}
	}
	return list
}

// normal returns the settings of list as go-git writes them after it read
// them. It leaves some out and adds others.
func normal(list []group) ([]group, error) {
	var b bytes.Buffer
	for _, s := range list {
		b.WriteString(s.header() + "\n")
		for _, v := range s.values {
			b.WriteString("\t" + s.key + " = " + quoteValue(v) + "\n")
		}
	}
	cfg, err := config.ReadConfig(&b)
	if err != nil {
		return nil, err
	}
	return marshaled(cfg), nil
}

// marshaled returns the settings that go-git writes for cfg.
func marshaled(cfg *config.Config) []group {
	// the error is about the text, which is not used
	_, _ = cfg.Marshal()
	return groups(cfg.Raw)
}

// differences returns the edits that bring a file from the settings old to
// the settings now. go-git writes both in the same way, so what it drops or
// adds in each file is no difference.
func differences(old, now []group) []configEdit {
	section := func(s *group) string { return strings.TrimSuffix(s.full, "."+strings.ToLower(s.key)) }
	before, after := map[string][]string{}, map[string]bool{}
	was, left, dropped := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, s := range old {
		before[s.full] = s.values
		was[section(&s)] = true
	}
	for _, s := range now {
		after[s.full] = true
		left[section(&s)] = true
	}
	var edits []configEdit
	for _, s := range old {
		switch name := section(&s); {
		case dropped[name]:
		case !left[name]:
			dropped[name] = true
			edits = append(edits, dropSection(name))
		case !after[s.full]:
			edits = append(edits, setTo(s.settingName))
		}
	}
	// go-git keeps the submodules in a map, which has no order
	slices.SortStableFunc(now, func(a, b group) int {
		if a.section != "submodule" || b.section != "submodule" {
			return 0
		}
		return cmp.Compare(a.sub, b.sub)
	})
	started := map[string]bool{}
	for _, s := range now {
		name := section(&s)
		if s.section == "submodule" && s.sub != "" && !was[name] {
			// go-git takes every setting of .gitmodules. Git takes these, and
			// an update that is a command is for no one to run
			if !started[name] && len(before["submodule.active"]) == 0 {
				edits = append(edits, setTo(inSection(s.section, s.sub, "active"), "true"))
			}
			started[name] = true
			switch s.key {
			case "url":
			case "update":
				if !slices.Contains([]string{"checkout", "rebase", "merge", "none"}, s.values[len(s.values)-1]) {
					continue
				}
			default:
				continue
			}
		}
		if !slices.Equal(before[s.full], s.values) {
			edits = append(edits, setTo(s.settingName, s.values...))
		}
	}
	return edits
}

// Config returns the configuration, with the setting core.autocrlf that holds.
func (s *packStore) Config() (*config.Config, error) {
	cfg, err := s.Storage.Config()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.read = groups(cfg.Raw)
	s.mu.Unlock()
	if s.autocrlf != "" {
		cfg.Core.AutoCRLF = s.autocrlf
	}
	return cfg, nil
}

// SetConfig stores what is not the same in cfg as in the configuration that
// was read last. go-git writes the whole file, and so drops its comments and
// some of its settings. The setting core.autocrlf stays as it is in the file.
func (s *packStore) SetConfig(cfg *config.Config) error {
	c := *cfg
	if s.autocrlf != "" {
		c.Core.AutoCRLF = cfg.Raw.Section("core").Option("autocrlf")
	}
	if s.g == nil {
		return s.Storage.SetConfig(&c)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, err := normal(s.read)
	if err != nil {
		return err
	}
	now := marshaled(&c)
	edits := differences(old, now)
	if len(edits) == 0 && len(s.read) > 0 {
		return nil
	}
	if err := s.g.changeFile(s.file, func(b []byte, list []setting) ([]byte, []setting, error) {
		if b != nil {
			return inOrder(edits...)(b, list)
		}
		text, err := c.Marshal()
		if err != nil {
			return nil, nil, fmt.Errorf("cannot write a configuration: %w", err)
		}
		list, err = parseSettings(s.file, text)
		return text, list, err
	}); err != nil {
		return err
	}
	s.read = now
	return nil
}
