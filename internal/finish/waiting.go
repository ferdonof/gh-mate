package finish

import "slices"

// Waiting reports whether time alone can open the gate: everything in the way is
// a check that is still running or has not shown up. It asks the gate itself,
// with those taken as passed, so a failed check, a review or a draft says no.
func Waiting(in Input) bool {
	if len(Gate(in)) == 0 {
		return false
	}
	settled := in
	settled.NoChecks = true
	settled.Checks = slices.Clone(in.Checks)
	for i, c := range settled.Checks {
		if !c.Done {
			settled.Checks[i].Done, settled.Checks[i].Conclusion = true, "success"
		}
	}
	for _, r := range in.Required {
		if !slices.ContainsFunc(in.Checks, r.metBy) {
			settled.Checks = append(settled.Checks, Check{Name: r.Name, App: r.App, Done: true, Conclusion: "success"})
		}
	}
	return len(Gate(settled)) == 0
}
