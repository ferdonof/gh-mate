package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

func decodeDoc(t *testing.T, e *startEnv) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(e.out.Bytes(), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, e.out)
	}
	return doc
}

// byBranch indexes the entries of a list of the document by their branch.
func byBranch(list any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, v := range list.([]any) {
		m := v.(map[string]any)
		out[m["branch"].(string)] = m
	}
	return out
}

func TestCleanupJSONSaysWhatItDeletedAndWhatItKept(t *testing.T) {
	e := cleanupEnv(t)
	if err := e.run(false, "", "cleanup", "--yes", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := decodeDoc(t, e)
	done, kept := byBranch(doc["branches"]), byBranch(doc["kept"])
	if doc["schema"] != 1.0 || doc["dry_run"] != false || len(done) != 3 || len(kept) != 2 {
		t.Fatalf("doc = %v", doc)
	}
	if m := done["chore/merged"]; m["pull_request"] != 7.0 || m["state"] != "merged" || m["deleted"] != true {
		t.Errorf("merged = %v", m)
	}
	if m := done["chore/closed"]; m["state"] != "closed" {
		t.Errorf("closed = %v", m)
	}
	if r, _ := kept["chore/extra"]["reason"].(string); !strings.Contains(r, "not in its finished PR") {
		t.Errorf("kept = %v", kept)
	}
	if !strings.Contains(e.errOut.String(), "Deleted chore/merged") {
		t.Errorf("the progress goes to stderr: %q", e.errOut)
	}
}

func TestCleanupJSONDryRunDeletesNothing(t *testing.T) {
	e := cleanupEnv(t)
	before := localBranches(t, e.dir)
	if err := e.run(false, "", "cleanup", "--dry-run", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := decodeDoc(t, e)
	if m := byBranch(doc["branches"])["chore/merged"]; doc["dry_run"] != true || m["deleted"] != false || localBranches(t, e.dir) != before {
		t.Errorf("doc = %v", doc)
	}
}

func TestCleanupJSONPrintsNoDocumentWhenItIsNotConfirmed(t *testing.T) {
	e := cleanupEnv(t)
	if err := e.run(true, "n\n", "cleanup", "--json"); err == nil || e.out.Len() != 0 {
		t.Errorf("err = %v stdout = %q", err, e.out)
	}
	if !strings.Contains(e.errOut.String(), "[y/N]") {
		t.Errorf("the question goes to stderr: %q", e.errOut)
	}
}

func TestCleanupJSONWithNothingToDoHasEmptyListsNotNull(t *testing.T) {
	e := newStartEnv(t)
	if err := e.run(false, "", "cleanup", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := decodeDoc(t, e)
	if b, _ := doc["branches"].([]any); b == nil || len(b) != 0 {
		t.Errorf("doc = %v", doc)
	}
	if k, _ := doc["kept"].([]any); k == nil {
		t.Errorf("doc = %v", doc)
	}
}

func TestCommandsJSONDescribesEveryActionAndFlag(t *testing.T) {
	e := newStartEnv(t)
	e.active = ""
	if err := e.run(false, "", "commands", "--json"); err != nil {
		t.Fatal(err)
	}
	doc := decodeDoc(t, e)
	actions := map[string]map[string]any{}
	for _, v := range doc["actions"].([]any) {
		m := v.(map[string]any)
		actions[m["name"].(string)] = m
	}
	for _, name := range []string{"start", "finish", "update", "tag", "ready", "abort", "cleanup", "status", "check", "init", "dashboard", "commit-msg"} {
		if actions[name] == nil {
			t.Errorf("no action %q in %v", name, doc)
		}
	}
	if doc["schema"] != 1.0 {
		t.Errorf("doc = %v", doc)
	}
	flags := map[string]map[string]any{}
	for _, v := range actions["finish"]["flags"].([]any) {
		m := v.(map[string]any)
		flags[m["name"].(string)] = m
	}
	if f := flags["timeout"]; f["type"] != "duration" || f["default"] != "30m0s" || f["description"] == "" {
		t.Errorf("timeout = %v", f)
	}
	if f, _ := actions["dashboard"]["flags"].([]any); f == nil {
		t.Errorf("no flags is an empty list, not null: %v", actions["dashboard"])
	}
	e.out.Reset()
	if err := e.run(false, "", "commands", "update", "--json"); err != nil {
		t.Fatal(err)
	}
	if got := decodeDoc(t, e)["actions"].([]any); len(got) != 1 {
		t.Errorf("one action = %v", got)
	}
}

func TestTheUsageOfEveryActionWithJSONSaysSo(t *testing.T) {
	e := newStartEnv(t)
	if err := e.run(false, "", "commands", "--json"); err != nil {
		t.Fatal(err)
	}
	for _, v := range decodeDoc(t, e)["actions"].([]any) {
		m := v.(map[string]any)
		for _, f := range m["flags"].([]any) {
			if f.(map[string]any)["name"] == "json" && !strings.Contains(m["usage"].(string), "--json") {
				t.Errorf("the usage of %v lacks --json: %v", m["name"], m["usage"])
			}
		}
	}
}
