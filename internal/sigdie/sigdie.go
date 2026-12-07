// Package sigdie ends the process by a signal, so that its parent sees what
// it sees when the signal ends a C program. The shell uses it, and so does
// an applet that runs as a whole process (D48, D49).
package sigdie
