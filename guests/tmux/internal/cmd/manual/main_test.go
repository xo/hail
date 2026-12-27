package main

import (
	"errors"
	"testing"
)

const page = `.\" $OpenBSD: tmux.1,v 1.1 2026/12/22 12:43:25 x Exp $
.\"
.\" Copyright (c) 2007 A Person
.\"
.\" Permission to use, copy, modify, and distribute this software
.\"
.Dd $Mdocdate: December 22 2026 $
.Os
.Sh NAME
.Sh DESCRIPTION
.Pa @SYSCONFDIR@/tmux.conf
`

func TestJoin(t *testing.T) {
	t.Parallel()
	notice, err := noticeOf(page)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Copyright (c) 2007 A Person\n\nPermission to use, copy, modify, and distribute this software\n"; notice != want {
		t.Errorf("noticeOf = %q, want %q", notice, want)
	}
	got, err := join(page, ".Sh INTRO\n", ".Sh DIFFERENCES\n", notice)
	if err != nil {
		t.Fatal(err)
	}
	want := page[:len(page)-len(".Os\n.Sh NAME\n.Sh DESCRIPTION\n.Pa @SYSCONFDIR@/tmux.conf\n")] +
		".Os hail\n.Sh NAME\n.Sh INTRO\n.Sh DESCRIPTION\n.Pa /etc/tmux.conf\n.Sh DIFFERENCES\n.Sh LICENSE\n.Bd -literal\n" + notice + ".Ed\n"
	if got != want {
		t.Errorf("join = %q, want %q", got, want)
	}
	for _, source := range []string{"", ".Os\n.Sh DESCRIPTION\n"} {
		if _, err := noticeOf(source); !errors.Is(err, errForm) {
			t.Errorf("noticeOf(%q) = %v, want %v", source, err, errForm)
		}
	}
	if _, err := join(".Sh NAME\n", "", "", notice); !errors.Is(err, errForm) {
		t.Errorf("join without a description = %v, want %v", err, errForm)
	}
}

func TestClean(t *testing.T) {
	t.Parallel()
	got, err := clean("\n\x1b[1mSEE\x1b[0m \x1b]8;;man:pty(4)\x1b\\pty(4)\x1b]8;;\x1b\\\n\n")
	if want := "\x1b[1mSEE\x1b[0m pty(4)\n"; err != nil || got != want {
		t.Errorf("clean = %q, %v, want %q", got, err, want)
	}
	for _, text := range []string{"\u2010\n", "\x1b[2J\n", "\t\n"} {
		if got, err := clean(text); !errors.Is(err, errForm) {
			t.Errorf("clean(%q) = %q, %v, want %v", text, got, err, errForm)
		}
	}
}

func TestMatched(t *testing.T) {
	t.Parallel()
	const hash = "0731f0dc0d71e412716c5e01c919610456bbb5b5"
	if got, err := matched("repository\tmatched\ntmux\t" + hash + "\n"); err != nil || got != hash {
		t.Errorf("matched = %q, %v", got, err)
	}
	for _, table := range []string{"", "repository\tmatched\ntmux\t\n", "matched\trepository\n" + hash + "\ttmux\n", "matched\n" + hash + "\n" + hash + "\n"} {
		if got, err := matched(table); !errors.Is(err, errForm) {
			t.Errorf("matched(%q) = %q, %v, want %v", table, got, err, errForm)
		}
	}
}
