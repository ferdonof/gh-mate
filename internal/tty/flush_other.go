//go:build !linux && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd && !windows

package tty

import "errors"

func flush(int) error {
	return errors.New("this system cannot drop typed-ahead input; answer with --yes")
}
