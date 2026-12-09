package less

// helpText is the text of the command h. It names the commands of hail,
// in the words of hail.
const helpText = `                   SUMMARY OF LESS COMMANDS

      Commands marked with * may be preceded by a number, N.

  h  H                 Show this help.
  q  :q  Q  :Q  ZZ     Exit.

                           MOVING

  e  ^E  j  ^N  CR  *  Forward  one line   (or N lines).
  y  ^Y  k  ^K  ^P  *  Backward one line   (or N lines).
  f  ^F  ^V  SPACE  *  Forward  one window (or N lines).
  b  ^B  ESC-v      *  Backward one window (or N lines).
  z                 *  Forward  one window (and set window to N).
  w                 *  Backward one window (and set window to N).
  ESC-SPACE         *  Forward  one window, but do not stop at end of file.
  d  ^D             *  Forward  one half-window (and set half-window to N).
  u  ^U             *  Backward one half-window (and set half-window to N).
  ESC-)  RightArrow *  Right one half screen width (or N positions).
  ESC-(  LeftArrow  *  Left  one half screen width (or N positions).
  ESC-{                Left to the first column.
  F                    Forward forever. Like "tail -f".
  r  ^R  ^L            Repaint screen.
  R                    Repaint screen.

                          SEARCHING

  /pattern          *  Search forward for (N-th) matching line.
  ?pattern          *  Search backward for (N-th) matching line.
  n                 *  Repeat previous search (for N-th occurrence).
  N                 *  Repeat previous search in reverse direction.
  ESC-u                Turn the marks of matches off or on.
  ESC-U                Forget the pattern of the last search.

  A search pattern can start with one or more of:
  ^N or !  Search for NON-matching lines.
  ^E or *  Search more than one file (hail searches the current file).
  ^F or @  Start search at FIRST file (for /) or last file (for ?).
  ^K       Mark the matches but do not move.
  ^R       Do not use REGULAR EXPRESSIONS.
  ^W       WRAP the search if no match is found.

                           JUMPING

  g  <  ESC-<       *  Go to first line in file (or line N).
  G  >  ESC->       *  Go to last line in file (or line N).
  p  %              *  Go to beginning of file (or N percent into file).
  m<letter>            Mark the current top line with <letter>.
  '<letter>            Go to a previously marked position.
  ''                   Go to the previous position.
  '^  '$               Go to the start or the end of the file.

                        CHANGING FILES

  :n                *  Examine the (N-th) next file from the command line.
  :p                *  Examine the (N-th) previous file from the command line.
  :x                *  Examine the first (or N-th) file from the command line.
  =  ^G  :f            Print current file name.

                    MISCELLANEOUS COMMANDS

  -<flag>              Toggle a command line option [see OPTIONS below].
  _<flag>              Display the setting of a command line option.
  V                    Print version number of "less".

  These commands are not in hail, because they run a program or write a
  file: !, |, v, s, #, :e and ^X^V.

                           OPTIONS

  The command - changes these options while less runs:

  -e  -E   Quit at the second end of the file, or at the first.
  -g  -G   Mark the match of the last search only, or no match.
  -i  -I   Ignore case in searches, or in searches and in patterns.
  -N       Show line numbers.
  -q  -Q   Ring no bell at the ends of the file, or never ring it.
  -r  -R   Show control characters, or the sequences of colors, as they are.
  -s       Show blank lines in a row as one.
  -S       Cut long lines in place of wrapping them.
`
