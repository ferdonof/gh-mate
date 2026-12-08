package cmd

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"testing"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/sys/unix"

	"gh-mate/internal/dashboard"
)

// onWrite passes the output on and calls then after each write.
type onWrite struct {
	w    io.Writer
	then func([]byte)
}

func (o onWrite) Write(p []byte) (int, error) {
	n, err := o.w.Write(p)
	o.then(p)
	return n, err
}

// A "y" typed before abort asks must not answer it, also from the dashboard.
func TestDashboardAbortIgnoresWhatWasTypedBeforeItsQuestion(t *testing.T) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no pseudo-terminals here: %v", err)
	}
	defer master.Close()
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()
	press := func(s string) {
		if _, err := master.WriteString(s); err != nil {
			t.Error(err)
		}
	}

	e, _ := dashEnv(t)
	d := e.deps("")
	d.In = slave
	opened := false
	d.Screen = func(_ context.Context, m dashboard.Model) (dashboard.Model, error) {
		if opened {
			return m, nil // quit
		}
		opened = true
		next, _ := m.Update(m.Init()())
		for _, k := range []string{"a", "y"} {
			next, _ = next.Update(tea.KeyPressMsg{Code: []rune(k)[0], Text: k})
		}
		press("y\n")
		// The echo proves the line reached the terminal.
		if _, err := bufio.NewReader(master).ReadString('\n'); err != nil {
			t.Error(err)
		}
		return next.(dashboard.Model), nil
	}
	root := NewRoot(d)
	root.SetArgs([]string{"dashboard"})
	root.SetOut(onWrite{e.out, func(p []byte) {
		if bytes.Contains(p, []byte("[y/N]")) || bytes.Contains(p, []byte("Press Enter")) {
			press("\n")
		}
	}})
	root.SetErr(e.errOut)
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	wantAll(t, e.errOut.String(), "not confirmed")
	if writes(e) != 0 || !e.remoteHas(t, featBranch) {
		t.Errorf("the earlier y must not delete anything:\n%s", e.out)
	}
}
