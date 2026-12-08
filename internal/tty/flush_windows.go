package tty

import "golang.org/x/sys/windows"

func flush(fd int) error {
	return windows.FlushConsoleInputBuffer(windows.Handle(fd)) // #nosec G115 -- a console handle, as returned by the file
}
