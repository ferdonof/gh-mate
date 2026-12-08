package cmd

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"gh-mate/internal/check"
	"gh-mate/internal/finish"
	"gh-mate/internal/ghapi"
)

const (
	pollEvery      = 20 * time.Second
	defaultTimeout = 30 * time.Minute
)

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// awaitReady returns the PR once nothing stands between it and the merge. With
// --auto it waits for what only time can bring; otherwise, and for anything
// else, it lists what is missing and stops. hint says so on a dry run.
func awaitReady(ctx context.Context, w *waiter, client *ghapi.Client, pr ghapi.PullRequest,
	inspect func(ghapi.PullRequest) ([]check.Violation, finish.Input, error), hint bool) (ghapi.PullRequest, error) {
	first := pr
	held := false // the last read was clean, after waiting
	for {
		violations, in, err := inspect(pr)
		if err != nil {
			return pr, err
		}
		missing := finish.Gate(in)
		waits := len(violations) == 0 && finish.Waiting(in)
		var pending []string
		switch {
		case len(violations)+len(missing) == 0:
			// CI may still be adding jobs: after a wait, the checks have to
			// be seen passing twice.
			if w.deadline.IsZero() || held {
				return pr, nil
			}
			held = true
		case w.auto && waits:
			held, pending = false, missing
		default:
			fmt.Fprintf(w.out, "PR #%d is not ready to finish:\n", pr.Number)
			for _, v := range violations {
				fmt.Fprintf(w.out, "  [%s] %s\n", v.Rule, v.Message)
			}
			for _, m := range missing {
				fmt.Fprintf(w.out, "  %s\n", m)
			}
			if hint && waits {
				fmt.Fprintln(w.out, "finish --auto would wait for these")
			}
			return pr, fmt.Errorf("%d thing(s) stand in the way; nothing was merged", len(violations)+len(missing))
		}
		if err := w.wait(ctx, pr.Number, pending); err != nil {
			return pr, err
		}
		if pr, err = reread(client, first); err != nil {
			return pr, err
		}
	}
}

// waiter paces finish --auto. Nothing is written while it waits.
type waiter struct {
	auto     bool
	out      io.Writer
	sleep    func(context.Context, time.Duration) error
	now      func() time.Time
	timeout  time.Duration
	deadline time.Time // zero until the first wait
	said     string
}

// wait says what is being waited for, when that changes, and pauses.
func (w *waiter) wait(ctx context.Context, number int, pending []string) error {
	if w.deadline.IsZero() {
		w.deadline = w.now().Add(w.timeout)
	}
	pause := pollEvery
	// Nothing pending is the confirming read of checks that passed: it is
	// never cut off.
	if len(pending) > 0 {
		left := w.deadline.Sub(w.now())
		if left <= 0 {
			return fmt.Errorf("PR #%d was still not ready after waiting %s; nothing was merged", number, w.timeout)
		}
		pause = min(pause, left)
	}
	if now := strings.Join(pending, "\n  "); len(pending) > 0 && now != w.said {
		fmt.Fprintf(w.out, "Waiting for PR #%d (up to %s, Ctrl-C stops without merging):\n  %s\n", number, w.timeout, now)
		w.said = now
	}
	return w.sleep(ctx, pause)
}

// reread is the PR as it is now. What is merged is what was first looked at, so
// a PR that moved, changed its target or closed ends the wait.
func reread(client *ghapi.Client, first ghapi.PullRequest) (ghapi.PullRequest, error) {
	now, err := client.PullRequest(first.Number)
	switch {
	case err != nil:
		return now, err
	case now.Merged:
		hint := ""
		if strings.HasPrefix(first.Head, "release/") || strings.HasPrefix(first.Head, "hotfix/") {
			hint = fmt.Sprintf("; to tag it, run: gh mate tag --pr %d", first.Number)
		}
		return now, fmt.Errorf("PR #%d was merged by someone else while waiting; this command did nothing%s", first.Number, hint)
	case now.State != "open":
		return now, fmt.Errorf("PR #%d is not open any more; nothing was merged", first.Number)
	case now.HeadSHA != first.HeadSHA || now.Head != first.Head || now.HeadRepo != first.HeadRepo:
		return now, fmt.Errorf("PR #%d moved while waiting; nothing was merged, look at the new commits and run finish again", first.Number)
	case now.Base != first.Base:
		return now, fmt.Errorf("the base of PR #%d changed while waiting; nothing was merged", first.Number)
	}
	return now, nil
}
