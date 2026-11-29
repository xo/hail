package interp

import "testing"

// TestPatternCompat runs the patterns of the compatibility chain, with
// what bash 5.3 printed for each script on 2026-11-29.
func TestPatternCompat(t *testing.T) {
	check(t, []scriptTest{
		{
			name:   "no pattern in a redirection in the POSIX mode",
			script: "echo hi > a.x; cat < *.x; set -o posix; cat < *.x; echo $?",
			stdout: "hi\n1\n",
			stderr: "bash: line 1: *.x: No such file or directory\n",
		},
		{
			name:   "a slash ends a bracket expression",
			script: `shopt -s nullglob; echo 1: [qwe/qwe] 2: [qwe\/qwe] 3: [qwe/`,
			stdout: "1: [qwe/qwe] 2: 3: [qwe/\n",
		},
		{
			name:   "characters of UTF-8",
			script: "LC_ALL=C.UTF-8; x=aéb; case $x in a?b) echo utf8;; esac; [[ é == [[:alpha:]] ]] && echo alpha\nLC_ALL=C; case $x in a?b) echo c;; *) echo bytes;; esac",
			stdout: "utf8\nalpha\nbytes\n",
		},
		{
			name:   "extquote in a parameter",
			script: `x=notOK x1=not; echo "${x#${$'x1'%$'t'}}"`,
			stdout: "tOK\n",
		},
		{
			name:   "a run of globstar counts as one",
			script: "shopt -s globstar; mkdir -p d/d; touch a.x d/d/f; echo **/**; echo d/**/",
			stdout: "a.x d d/d d/d/f\nd/ d/d/\n",
		},
	})
}
