package tty

import (
	"bufio"
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// openPty returns both ends of a new pseudo-terminal.
func openPty(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no pseudo-terminals here: %v", err)
	}
	t.Cleanup(func() { _ = master.Close() })
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = slave.Close() })
	return master, slave
}

// A key typed before a question was asked must not answer it.
func TestFlushDropsWhatWasTypedBefore(t *testing.T) {
	master, slave := openPty(t)
	if _, err := master.WriteString("y\n"); err != nil {
		t.Fatal(err)
	}
	// The echo proves the line reached the terminal.
	if _, err := bufio.NewReader(master).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	if err := Flush(slave); err != nil {
		t.Fatal(err)
	}
	if _, err := master.WriteString("n\n"); err != nil {
		t.Fatal(err)
	}
	got, err := bufio.NewReader(slave).ReadString('\n')
	if err != nil || got != "n\n" {
		t.Errorf("read %q %v, want the answer typed after", got, err)
	}
}

// A file that is not a terminal has no type-ahead to drop.
func TestFlushLeavesAPipeAlone(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	_, _ = w.WriteString("y\n")
	_ = w.Close()
	if err := Flush(r); err != nil {
		t.Fatal(err)
	}
	if got, _ := bufio.NewReader(r).ReadString('\n'); got != "y\n" {
		t.Errorf("read %q", got)
	}
}
