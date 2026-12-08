// Package tty holds the one thing gh mate asks of a terminal beyond reading it.
package tty

import (
	"os"

	"golang.org/x/term"
)

// Flush drops the input typed on f that nothing has read yet, so that a key
// pressed before a question cannot answer it. It does nothing when f is not a
// terminal. An error means the old input may still be there.
func Flush(f *os.File) error {
	fd := int(f.Fd()) // #nosec G115 -- a file descriptor fits in an int
	if !term.IsTerminal(fd) {
		return nil
	}
	return flush(fd)
}
