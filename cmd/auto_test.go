package cmd

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

const (
	noRuns      = `{"total_count":0,"check_runs":[]}`
	runningRuns = `{"total_count":1,"check_runs":[{"name":"build","status":"in_progress"}]}`
	failedRuns  = `{"total_count":2,"check_runs":[{"name":"build","status":"in_progress"},{"name":"lint","status":"completed","conclusion":"failure"}]}`
)

// autoEnv is finishEnv whose checks are runs, and whose waits are counted: after
// the nth one, step changes what the API answers.
func autoEnv(t *testing.T, runs string, step func(e *startEnv, tip string, n int)) (*startEnv, string, *int) {
	e, tip := finishEnv(t)
	e.serveGate(tip, runs, `{"total_count":0,"statuses":[]}`, approval(tip))
	e.pages[prPath] = openPR(featBranch, "develop", tip, false)
	waits := new(int)
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return clock }
	e.sleep = func(_ context.Context, d time.Duration) error {
		clock = clock.Add(d)
		*waits++
		if *waits > 500 {
			return errors.New("it never stops")
		}
		if step != nil {
			step(e, tip, *waits)
		}
		return nil
	}
	return e, tip, waits
}

func checksOf(e *startEnv, tip, runs string) {
	e.pages["repos/acme/gh-mate/commits/"+tip+"/check-runs?per_page=100"] = runs
}

func TestFinishAutoWaitsForTheChecksAndMergesTheHeadItSaw(t *testing.T) {
	for name, runs := range map[string]string{"running": runningRuns, "not registered yet": noRuns} {
		t.Run(name, func(t *testing.T) {
			e, tip, waits := autoEnv(t, runs, func(e *startEnv, tip string, n int) { checksOf(e, tip, greenRuns) })
			if err := e.run(false, "", "finish", "--auto"); err != nil {
				t.Fatal(err, e.out)
			}
			want := mergePath + ` {"merge_method":"squash","sha":"` + tip + `"}`
			if len(e.puts) != 1 || e.puts[0] != want {
				t.Errorf("puts = %v", e.puts)
			}
			// One to see them pass, one to see it hold.
			if *waits != 2 || !strings.Contains(e.out.String(), "Waiting") {
				t.Errorf("waits = %d\n%s", *waits, e.out)
			}
		})
	}
}

func TestFinishAutoWaitsForARequiredCheckThatIsNotThereYet(t *testing.T) {
	e, _, waits := autoEnv(t, greenRuns, func(e *startEnv, tip string, n int) {
		if n == 2 {
			checksOf(e, tip, `{"total_count":2,"check_runs":[{"name":"build","status":"completed","conclusion":"success"},{"name":"unit","status":"completed","conclusion":"success"}]}`)
		}
	})
	e.require("develop", "unit", "[]")
	if err := e.run(false, "", "finish", "--auto"); err != nil || len(e.puts) != 1 || *waits != 3 {
		t.Errorf("err=%v puts=%v waits=%d\n%s", err, e.puts, *waits, e.out)
	}
}

// A second job that registers after the first one passed starts the wait again.
func TestFinishAutoKeepsWaitingWhenACheckAppearsAfterTheOthersPassed(t *testing.T) {
	e, _, waits := autoEnv(t, runningRuns, func(e *startEnv, tip string, n int) {
		switch n {
		case 1, 3:
			checksOf(e, tip, greenRuns)
		case 2:
			checksOf(e, tip, runningRuns)
		}
	})
	if err := e.run(false, "", "finish", "--auto"); err != nil || len(e.puts) != 1 || *waits != 4 {
		t.Errorf("err=%v puts=%v waits=%d", err, e.puts, *waits)
	}
}

func TestFinishAutoStopsAtOnceWhenWaitingCannotHelp(t *testing.T) {
	for name, arrange := range map[string]func(e *startEnv, tip string){
		"a check failed": func(e *startEnv, tip string) { checksOf(e, tip, failedRuns) },
		"no approval":    func(e *startEnv, _ string) { e.pages["repos/acme/gh-mate/pulls/7/reviews?per_page=100"] = "[]" },
		"a draft": func(e *startEnv, tip string) {
			e.pages[e.prList(featBranch)] = "[" + openPR(featBranch, "develop", tip, true) + "]"
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, tip, waits := autoEnv(t, runningRuns, nil)
			arrange(e, tip)
			if err := e.run(false, "", "finish", "--auto"); err == nil || *waits != 0 || len(e.puts) != 0 {
				t.Errorf("err=%v waits=%d puts=%v", err, *waits, e.puts)
			}
		})
	}
}

func TestFinishAutoMergesNothingWhenThePRChangesWhileWaiting(t *testing.T) {
	other := strings.Repeat("a", 40)
	for name, change := range map[string]struct{ pr, want string }{
		"new commit": {openPR(featBranch, "develop", other, false), "moved"},
		"new base":   {openPR(featBranch, "main", "TIP", false), "base"},
		"draft":      {openPR(featBranch, "develop", "TIP", true), "stand"},
		"closed":     {strings.Replace(openPR(featBranch, "develop", "TIP", false), `"state":"open"`, `"state":"closed"`, 1), "not open"},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, _ := autoEnv(t, runningRuns, func(e *startEnv, tip string, n int) {
				e.pages[prPath] = strings.ReplaceAll(change.pr, "TIP", tip)
				checksOf(e, tip, greenRuns)
			})
			err := e.run(false, "", "finish", "--auto")
			if err == nil || len(e.puts) != 0 || !strings.Contains(err.Error(), change.want) {
				t.Errorf("err=%v puts=%v", err, e.puts)
			}
		})
	}
}

func TestFinishAutoGivesUpAfterTheTimeout(t *testing.T) {
	e, _, waits := autoEnv(t, runningRuns, nil)
	err := e.run(false, "", "finish", "--auto", "--timeout", "1m")
	if err == nil || !strings.Contains(err.Error(), "1m") || len(e.puts) != 0 || *waits < 2 || *waits > 10 {
		t.Errorf("err=%v waits=%d puts=%v", err, *waits, e.puts)
	}
}

func TestFinishAutoFlags(t *testing.T) {
	for _, args := range [][]string{{"finish", "--timeout", "1m"}, {"finish", "--auto", "--timeout", "0s"}} {
		e, _, _ := autoEnv(t, greenRuns, nil)
		if err := e.run(false, "", args...); err == nil || len(e.puts) != 0 {
			t.Errorf("%v: %v %v", args, err, e.puts)
		}
	}
}

func TestFinishAutoDryRunDoesNotWait(t *testing.T) {
	e, _, waits := autoEnv(t, runningRuns, nil)
	if err := e.run(false, "", "finish", "--auto", "--dry-run"); err == nil || *waits != 0 {
		t.Errorf("err=%v waits=%d", err, *waits)
	}
	if !strings.Contains(e.out.String(), "--auto would wait") {
		t.Errorf("out = %s", e.out)
	}
}

// The policy of the target can change during a long wait.
func TestFinishAutoAppliesTheConfigurationOfTheTargetAsItIsAtTheMerge(t *testing.T) {
	e, _, _ := autoEnv(t, runningRuns, func(e *startEnv, tip string, _ int) {
		e.pages[cfgDevelop] = base64File("[services]\n    list = billing\n[commits]\n    convention = conventional\n")
		e.pages["repos/acme/gh-mate/pulls/7/commits?per_page=100"] = `[{"commit":{"message":"not conventional"}}]`
		checksOf(e, tip, greenRuns)
	})
	if err := e.run(false, "", "finish", "--auto"); err == nil || len(e.puts) != 0 || !strings.Contains(e.out.String(), "[commits]") {
		t.Errorf("err=%v puts=%v\n%s", err, e.puts, e.out)
	}
}

func TestFinishAutoNeverSleepsPastItsTimeout(t *testing.T) {
	e, _, _ := autoEnv(t, runningRuns, nil)
	var slept time.Duration
	tick := e.sleep
	e.sleep = func(ctx context.Context, d time.Duration) error { slept += d; return tick(ctx, d) }
	if err := e.run(false, "", "finish", "--auto", "--timeout", "30s"); err == nil || slept != 30*time.Second {
		t.Errorf("err=%v slept=%s", err, slept)
	}
}

// Slow API reads count against the timeout like the pauses do.
func TestFinishAutoTimeoutIsTimeOnTheClock(t *testing.T) {
	e, _, waits := autoEnv(t, runningRuns, nil)
	clock := e.now()
	e.now = func() time.Time { return clock }
	e.sleep = func(_ context.Context, d time.Duration) error {
		*waits++
		if *waits > 500 {
			return errors.New("it never stops")
		}
		clock = clock.Add(d + time.Minute) // a round of slow reads
		return nil
	}
	if err := e.run(false, "", "finish", "--auto", "--timeout", "3m"); err == nil || *waits != 3 {
		t.Errorf("err=%v waits=%d", err, *waits)
	}
}

func TestFinishAutoSaysWhenSomebodyElseMergedThePR(t *testing.T) {
	e, _, _ := autoEnv(t, runningRuns, func(e *startEnv, tip string, _ int) {
		e.pages[prPath] = strings.Replace(openPR(featBranch, "develop", tip, false), `"state":"open"`, `"state":"closed","merged":true`, 1)
	})
	err := e.run(false, "", "finish", "--auto")
	if err == nil || len(e.puts) != 0 || !strings.Contains(err.Error(), "merged by someone else") {
		t.Errorf("err=%v puts=%v", err, e.puts)
	}
}

// A release merged by somebody else while finish --auto waits was never tagged
// by this command: the error says which command does it. A feature has no tag
// to give, so it gets no hint.
func TestFinishAutoTellsHowToTagAReleaseMergedByOthersWhileWaiting(t *testing.T) {
	for _, tag := range []bool{true, false} {
		var e *startEnv
		var head, base, labels string
		if tag {
			var branch string
			e, branch = releaseFinish(t)
			head, base, labels = branch, "main", "release-type/minor"
		} else {
			e, _, _ = autoEnv(t, runningRuns, nil)
			head, base = featBranch, "develop"
		}
		tip := strings.Repeat("a", 40)
		if tag {
			tip = gitIn(t, e.dir, "rev-parse", head)
			e.serveGate(tip, runningRuns, `{"total_count":0,"statuses":[]}`, approval(tip))
		}
		var ls []string
		if labels != "" {
			ls = append(ls, labels)
		}
		if tag {
			e.pages[prPath] = openPR(head, base, tip, false, ls...)
		}
		e.now = func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }
		e.sleep = func(context.Context, time.Duration) error {
			e.pages[prPath] = strings.Replace(openPR(head, base, tip, false, ls...), `"state":"open"`, `"state":"closed","merged":true`, 1)
			return nil
		}
		err := e.run(false, "", "finish", "--auto", "--pr", "7")
		if err == nil || !strings.Contains(err.Error(), "merged by someone else") {
			t.Errorf("tag=%v: err=%v", tag, err)
			continue
		}
		if has := strings.Contains(err.Error(), "gh mate tag --pr 7"); has != tag {
			t.Errorf("tag=%v: the hint is %v: %v", tag, has, err)
		}
		if len(e.puts) != 0 {
			t.Errorf("tag=%v: nothing may be merged: %v", tag, e.puts)
		}
	}
}
