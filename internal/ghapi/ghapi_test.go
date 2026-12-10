package ghapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
)

// fake serves canned JSON by exact request path; an unexpected path fails the
// test, so a wrong or unescaped URL cannot slip through.
type fake struct {
	patches     []string
	patchAnswer string
	t           *testing.T
	pages       map[string]string
	calls       []string
	posts       []string // "path body" of every write
	postFn      func(path string) (string, error)
	puts        []string // "path body" of every PUT
	putErr      error
}

type gqlFake struct {
	queries []string
	vars    []map[string]interface{}
	answer  string
	err     error
}

func (g *gqlFake) Do(query string, vars map[string]interface{}, resp interface{}) error {
	g.queries = append(g.queries, query)
	g.vars = append(g.vars, vars)
	if g.err != nil {
		return g.err
	}
	return json.Unmarshal([]byte(g.answer), resp)
}

func (f *fake) Put(path string, body io.Reader, resp interface{}) error {
	data, _ := io.ReadAll(body)
	f.puts = append(f.puts, path+" "+string(data))
	if f.putErr != nil {
		return f.putErr
	}
	return json.Unmarshal([]byte(`{}`), resp)
}

func (f *fake) Patch(path string, body io.Reader, resp interface{}) error {
	data, _ := io.ReadAll(body)
	f.patches = append(f.patches, path+" "+string(data))
	if f.patchAnswer == "" {
		return nil
	}
	return json.Unmarshal([]byte(f.patchAnswer), resp)
}

func (f *fake) Post(path string, body io.Reader, resp interface{}) error {
	data, _ := io.ReadAll(body)
	f.posts = append(f.posts, path+" "+string(data))
	if f.postFn == nil {
		return errors.New("unexpected write")
	}
	out, err := f.postFn(path)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(out), resp)
}

func (f *fake) Get(path string, resp interface{}) error {
	f.calls = append(f.calls, path)
	body, ok := f.pages[path]
	if !ok {
		f.t.Errorf("unexpected request: %s", path)
		return errors.New("unexpected request")
	}
	if strings.HasPrefix(body, "HTTP ") {
		var code int
		fmt.Sscanf(body, "HTTP %d", &code)
		msg := "stub"
		if parts := strings.SplitN(body, " ", 3); len(parts) == 3 {
			msg = parts[2]
		}
		return &api.HTTPError{StatusCode: code, Message: msg}
	}
	return json.Unmarshal([]byte(body), resp)
}

func newClient(t *testing.T, pages map[string]string) (*Client, *fake) {
	f := &fake{t: t, pages: pages}
	c, err := New(f, "acme/gh-mate")
	if err != nil {
		t.Fatal(err)
	}
	return c, f
}

func TestNewRejectsAnInvalidRepository(t *testing.T) {
	for _, r := range []string{"", "acme", "acme/x/y", "--flag/x", "acme/../x", "acme/a b", "acme/x?y=1", "acme/x#f"} {
		if _, err := New(&fake{t: t}, r); err == nil {
			t.Errorf("%q: expected an error", r)
		}
	}
}

func TestPullRequest(t *testing.T) {
	c, _ := newClient(t, map[string]string{
		"repos/acme/gh-mate/pulls/7": `{"number":7,"state":"open","head":{"ref":"feature/proj-1-x"},"base":{"ref":"develop"},"labels":[{"name":"bug"},{"name":"release-type/minor"}]}`,
	})
	pr, err := c.PullRequest(7)
	if err != nil {
		t.Fatal(err)
	}
	if pr.State != "open" || pr.Number != 7 || pr.Head != "feature/proj-1-x" || pr.Base != "develop" || len(pr.Labels) != 2 || pr.Labels[1] != "release-type/minor" {
		t.Errorf("got %+v", pr)
	}
	if _, err := c.PullRequest(0); err == nil {
		t.Error("a PR number must be positive")
	}
	if _, err := c.PullRequest(-3); err == nil {
		t.Error("a PR number must be positive")
	}
}

func TestPullRequestState(t *testing.T) {
	c, _ := newClient(t, map[string]string{"repos/acme/gh-mate/pulls/8": `{"number":8,"state":"closed","merged":true,"head":{"ref":"a"},"base":{"ref":"b"}}`})
	pr, err := c.PullRequest(8)
	if err != nil || pr.State != "closed" || !pr.Merged {
		t.Errorf("got %+v, %v", pr, err)
	}
}

func TestPullRequestForBranch(t *testing.T) {
	path := "repos/acme/gh-mate/pulls?head=acme%3Afeature%2Fproj-1-x&per_page=100&state=open"
	one := `[{"number":7,"head":{"ref":"feature/proj-1-x"},"base":{"ref":"develop"},"labels":[]}]`
	c, _ := newClient(t, map[string]string{path: one})
	pr, err := c.PullRequestForBranch("feature/proj-1-x")
	if err != nil || pr.Number != 7 {
		t.Fatalf("got %+v, %v", pr, err)
	}

	c, _ = newClient(t, map[string]string{path: `[]`})
	if _, err := c.PullRequestForBranch("feature/proj-1-x"); !errors.Is(err, ErrNoPullRequest) {
		t.Errorf("err = %v", err)
	}

	two := `[{"number":7,"head":{"ref":"feature/proj-1-x"},"base":{"ref":"develop"}},{"number":8,"head":{"ref":"feature/proj-1-x"},"base":{"ref":"main"}}]`
	c, _ = newClient(t, map[string]string{path: two})
	if _, err := c.PullRequestForBranch("feature/proj-1-x"); err == nil || !strings.Contains(err.Error(), "several") {
		t.Errorf("err = %v", err)
	}
}

func TestPullRequestForBranchEscapesTheBranch(t *testing.T) {
	c, f := newClient(t, map[string]string{})
	_, _ = c.PullRequestForBranch("x&state=all#y z")
	if len(f.calls) != 0 {
		t.Errorf("an invalid branch must never reach the API: %v", f.calls)
	}
}

func TestFile(t *testing.T) {
	content := "[mate]\n    main = master\n"
	enc := base64.StdEncoding.EncodeToString([]byte(content))
	enc = enc[:10] + "\n" + enc[10:] // the API wraps lines
	path := "repos/acme/gh-mate/contents/.gh-mate?ref=develop"
	c, _ := newClient(t, map[string]string{path: fmt.Sprintf(`{"type":"file","encoding":"base64","size":%d,"content":%q}`, len(content), enc)})
	data, found, err := c.File(".gh-mate", "develop")
	if err != nil || !found || string(data) != content {
		t.Fatalf("got %q %v %v", data, found, err)
	}

	old := "repos/acme/gh-mate/contents/.gh-flow?ref=develop"
	// The file of the old name is refused, and not knowing is an error too.
	for _, answer := range []string{`{"type":"file","encoding":"base64","content":""}`, "HTTP 500"} {
		c, _ = newClient(t, map[string]string{path: "HTTP 404", old: answer})
		if _, found, err := c.File(".gh-mate", "develop"); err == nil || found {
			t.Errorf("%s: found=%v err=%v", answer, found, err)
		}
	}

	c, _ = newClient(t, map[string]string{path: "HTTP 404", old: "HTTP 404"})
	if data, found, err := c.File(".gh-mate", "develop"); err != nil || found || data != nil {
		t.Errorf("404 means not found: %q %v %v", data, found, err)
	}

	c, _ = newClient(t, map[string]string{path: "HTTP 500"})
	if _, _, err := c.File(".gh-mate", "develop"); err == nil {
		t.Error("a server error must be an error, never a missing file")
	}

	c, _ = newClient(t, map[string]string{path: `[{"name":"a"}]`})
	if _, _, err := c.File(".gh-mate", "develop"); err == nil {
		t.Error("a directory is not a file")
	}

	c, _ = newClient(t, map[string]string{path: `{"type":"file","encoding":"none","content":""}`})
	if _, _, err := c.File(".gh-mate", "develop"); err == nil {
		t.Error("an unexpected encoding must fail")
	}

	big := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", MaxFileSize+1)))
	c, _ = newClient(t, map[string]string{path: fmt.Sprintf(`{"type":"file","encoding":"base64","size":%d,"content":%q}`, MaxFileSize+1, big)})
	if _, _, err := c.File(".gh-mate", "develop"); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("a huge file must be refused: %v", err)
	}

	c, _ = newClient(t, map[string]string{path: `{"type":"file","encoding":"base64","size":3,"content":"!!!not base64!!!"}`})
	if _, _, err := c.File(".gh-mate", "develop"); err == nil {
		t.Error("invalid base64 must fail")
	}
}

func TestFileRefusesHostileRefsAndPaths(t *testing.T) {
	c, f := newClient(t, map[string]string{})
	for _, ref := range []string{"", "a b", "x&ref=y", "--x", "a\nb"} {
		if _, _, err := c.File(".gh-mate", ref); err == nil {
			t.Errorf("ref %q: expected an error", ref)
		}
	}
	for _, p := range []string{"", "../x", "/etc/passwd", "a?b", ".gh-mate#x"} {
		if _, _, err := c.File(p, "develop"); err == nil {
			t.Errorf("path %q: expected an error", p)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("nothing hostile may reach the API: %v", f.calls)
	}
}

func refs(prefix string, from, to int) string {
	var items []string
	for i := from; i < to; i++ {
		items = append(items, fmt.Sprintf(`{"ref":"refs/tags/%s1.%d.0"}`, prefix, i))
	}
	return "[" + strings.Join(items, ",") + "]"
}

func TestTags(t *testing.T) {
	c, _ := newClient(t, map[string]string{
		"repos/acme/gh-mate/git/matching-refs/tags/billing/": `[{"ref":"refs/tags/billing/1.4.0"},{"ref":"refs/tags/billing/1.5.0"}]`,
	})
	tags, err := c.Tags("billing/")
	if err != nil || strings.Join(tags, ",") != "billing/1.4.0,billing/1.5.0" {
		t.Fatalf("got %v, %v", tags, err)
	}
}

// Measured against github.com: matching-refs returns EVERY matching ref in one
// response (130 of 130) and ignores page and per_page. Asking for pages would
// loop on the same answer.
func TestTagsReadsEverythingInOneRequest(t *testing.T) {
	c, f := newClient(t, map[string]string{"repos/acme/gh-mate/git/matching-refs/tags/": refs("", 0, 130)})
	tags, err := c.Tags("")
	if err != nil || len(tags) != 130 {
		t.Fatalf("got %d tags, %v", len(tags), err)
	}
	if len(f.calls) != 1 || strings.Contains(f.calls[0], "page") {
		t.Errorf("calls = %v", f.calls)
	}
}

func TestTagsFailClosed(t *testing.T) {
	c, _ := newClient(t, map[string]string{"repos/acme/gh-mate/git/matching-refs/tags/billing/": "HTTP 500"})
	if _, err := c.Tags("billing/"); err == nil {
		t.Error("an API error must not look like 'no tags'")
	}

	c, _ = newClient(t, map[string]string{"repos/acme/gh-mate/git/matching-refs/tags/": refs("", 0, MaxTags+1)})
	if _, err := c.Tags(""); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Errorf("an unbounded list must be refused, not truncated: %v", err)
	}

	c, f := newClient(t, map[string]string{})
	for _, prefix := range []string{"../x/", "a b/", "x?y/", "a/b/", "--x/", "billing"} {
		if _, err := c.Tags(prefix); err == nil {
			t.Errorf("prefix %q: expected an error", prefix)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("nothing hostile may reach the API: %v", f.calls)
	}
}

func TestTagsRejectsAResponseWithOtherRefs(t *testing.T) {
	c, _ := newClient(t, map[string]string{
		"repos/acme/gh-mate/git/matching-refs/tags/billing/": `[{"ref":"refs/heads/billing/1.4.0"},{"ref":"refs/tags/billing/1.5.0"}]`,
	})
	tags, err := c.Tags("billing/")
	if err != nil || len(tags) != 1 || tags[0] != "billing/1.5.0" {
		t.Errorf("only refs/tags/ entries count: %v %v", tags, err)
	}
}

func TestCreatePullRequestSendsADraftWithTheGivenFields(t *testing.T) {
	c, f := newClient(t, nil)
	f.postFn = func(string) (string, error) {
		return `{"number":9,"state":"open","html_url":"https://github.com/acme/gh-mate/pull/9","head":{"ref":"feature/proj-1-x"},"base":{"ref":"develop"},"labels":[]}`, nil
	}
	pr, err := c.CreatePullRequest(NewPullRequest{Title: "feat: \"x\"", Body: "b", Head: "feature/proj-1-x", Base: "develop"})
	if err != nil || pr.Number != 9 || pr.URL != "https://github.com/acme/gh-mate/pull/9" {
		t.Fatalf("%+v %v", pr, err)
	}
	if len(f.posts) != 1 || !strings.HasPrefix(f.posts[0], "repos/acme/gh-mate/pulls ") {
		t.Fatalf("posts = %v", f.posts)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(strings.TrimPrefix(f.posts[0], "repos/acme/gh-mate/pulls ")), &sent); err != nil {
		t.Fatal(err)
	}
	if sent["draft"] != true || sent["head"] != "feature/proj-1-x" || sent["base"] != "develop" || sent["title"] != `feat: "x"` {
		t.Errorf("sent = %v", sent)
	}
}

func TestCreatePullRequestRefusesHostileRefsAndFailsClosed(t *testing.T) {
	c, f := newClient(t, nil)
	for _, in := range []NewPullRequest{
		{Title: "t", Head: "--x", Base: "develop"},
		{Title: "t", Head: "a..b", Base: "develop"},
		{Title: "t", Head: "ok", Base: "b d"},
		{Title: "", Head: "ok", Base: "develop"},
	} {
		if _, err := c.CreatePullRequest(in); err == nil {
			t.Errorf("%+v: expected an error", in)
		}
	}
	if len(f.posts) != 0 {
		t.Errorf("nothing hostile may be sent: %v", f.posts)
	}
	f.postFn = func(string) (string, error) { return "", &api.HTTPError{StatusCode: 422, Message: "stub"} }
	if _, err := c.CreatePullRequest(NewPullRequest{Title: "t", Head: "ok", Base: "develop"}); err == nil {
		t.Error("an API error must be an error")
	}
	f.postFn = func(string) (string, error) { return `{"number":0}`, nil }
	if _, err := c.CreatePullRequest(NewPullRequest{Title: "t", Head: "ok", Base: "develop"}); err == nil {
		t.Error("an answer with no PR number must be an error")
	}
}

func TestAddLabels(t *testing.T) {
	c, f := newClient(t, nil)
	f.postFn = func(string) (string, error) { return `[]`, nil }
	if err := c.AddLabels(9, "release-type/minor"); err != nil {
		t.Fatal(err)
	}
	if len(f.posts) != 1 || f.posts[0] != `repos/acme/gh-mate/issues/9/labels {"labels":["release-type/minor"]}` {
		t.Errorf("posts = %v", f.posts)
	}
	f.posts = nil
	for _, bad := range []string{"", "--x", "a\nb", "x\x1b[2J"} {
		if err := c.AddLabels(9, bad); err == nil {
			t.Errorf("label %q: expected an error", bad)
		}
	}
	if err := c.AddLabels(0, "ok"); err == nil {
		t.Error("PR number 0")
	}
	if len(f.posts) != 0 {
		t.Errorf("nothing hostile may be sent: %v", f.posts)
	}
}

const sha40 = "0123456789abcdef0123456789abcdef01234567"

func TestPullRequestCarriesTheMergeCommitOnlyWhenItIsAHash(t *testing.T) {
	for body, want := range map[string]string{
		`{"number":8,"state":"closed","merged":true,"merge_commit_sha":"` + sha40 + `","title":"t","head":{"ref":"a"},"base":{"ref":"b"}}`: sha40,
		`{"number":8,"state":"closed","merged":true,"merge_commit_sha":"--upload-pack=x","head":{"ref":"a"},"base":{"ref":"b"}}`:           "",
		`{"number":8,"state":"open","merge_commit_sha":null,"head":{"ref":"a"},"base":{"ref":"b"}}`:                                        "",
	} {
		c, _ := newClient(t, map[string]string{"repos/acme/gh-mate/pulls/8": body})
		pr, err := c.PullRequest(8)
		if err != nil || pr.MergeSHA != want {
			t.Errorf("%s: got %q, %v", body, pr.MergeSHA, err)
		}
	}
}

func TestMergedPullRequestForBranch(t *testing.T) {
	list := `repos/acme/gh-mate/pulls?head=acme%3Arelease%2Fx-1.0.0&per_page=100&state=all`
	one := func(n int, merged bool) string {
		return fmt.Sprintf(`{"number":%d,"state":"closed","merged_at":%s,"head":{"ref":"release/x-1.0.0"},"base":{"ref":"main"}}`, n, map[bool]string{true: `"2026-01-01T00:00:00Z"`, false: "null"}[merged])
	}
	c, _ := newClient(t, map[string]string{list: "[" + one(5, false) + "," + one(4, true) + "]"})
	pr, err := c.MergedPullRequestForBranch("release/x-1.0.0")
	if err != nil || pr.Number != 4 {
		t.Fatalf("a closed PR that was never merged must be skipped: %+v %v", pr, err)
	}
	c, _ = newClient(t, map[string]string{list: "[" + one(5, false) + "]"})
	if _, err := c.MergedPullRequestForBranch("release/x-1.0.0"); !errors.Is(err, ErrNoPullRequest) {
		t.Errorf("err = %v", err)
	}
	c, _ = newClient(t, map[string]string{list: "[" + one(6, true) + "," + one(4, true) + "]"})
	if _, err := c.MergedPullRequestForBranch("release/x-1.0.0"); err == nil {
		t.Error("two merged PRs for one branch is ambiguous: refuse")
	}
}

func TestTagRefsCarryTheCommit(t *testing.T) {
	c, _ := newClient(t, map[string]string{"repos/acme/gh-mate/git/matching-refs/tags/svc/": `[{"ref":"refs/tags/svc/1.0.0","object":{"sha":"` + sha40 + `","type":"commit"}},{"ref":"refs/tags/svc/1.1.0","object":{"sha":"zz","type":"commit"}}]`})
	refs, err := c.TagRefs("svc/")
	if err != nil || len(refs) != 2 || refs[0].Name != "svc/1.0.0" || refs[0].SHA != sha40 || refs[1].SHA != "" {
		t.Errorf("%+v %v (a malformed sha must come back empty, never trusted)", refs, err)
	}
}

func TestCreateTag(t *testing.T) {
	c, f := newClient(t, nil)
	f.postFn = func(string) (string, error) { return `{}`, nil }
	if err := c.CreateTag("svc/1.2.0", sha40); err != nil {
		t.Fatal(err)
	}
	want := `repos/acme/gh-mate/git/refs {"ref":"refs/tags/svc/1.2.0","sha":"` + sha40 + `"}`
	if len(f.posts) != 1 || f.posts[0] != want {
		t.Errorf("posts = %v", f.posts)
	}
	f.posts = nil
	for _, bad := range [][2]string{{"--x", sha40}, {"a..b", sha40}, {"ok/1.0.0", "main"}, {"ok/1.0.0", ""}, {"ok/1.0.0", sha40 + "0"}} {
		if err := c.CreateTag(bad[0], bad[1]); err == nil {
			t.Errorf("%v: expected an error", bad)
		}
	}
	if len(f.posts) != 0 {
		t.Errorf("nothing hostile may be sent: %v", f.posts)
	}
}

func TestReleaseExistsAndCreate(t *testing.T) {
	c, f := newClient(t, map[string]string{
		"repos/acme/gh-mate/releases/tags/svc/1.0.0": `{"id":1}`,
		"repos/acme/gh-mate/releases/tags/svc/1.1.0": "HTTP 404",
		"repos/acme/gh-mate/releases/tags/svc/1.2.0": "HTTP 500",
	})
	if ok, err := c.ReleaseExists("svc/1.0.0"); err != nil || !ok {
		t.Errorf("exists = %v %v", ok, err)
	}
	if ok, err := c.ReleaseExists("svc/1.1.0"); err != nil || ok {
		t.Errorf("a 404 means no release: %v %v", ok, err)
	}
	if _, err := c.ReleaseExists("svc/1.2.0"); err == nil {
		t.Error("a server error must not look like 'no release'")
	}
	f.postFn = func(string) (string, error) { return `{"id":2}`, nil }
	if err := c.CreateRelease("svc/1.1.0", "svc 1.1.0", "notes \"q\"", false); err != nil {
		t.Fatal(err)
	}
	if len(f.posts) != 1 || !strings.Contains(f.posts[0], `"tag_name":"svc/1.1.0"`) || !strings.Contains(f.posts[0], `"draft":false`) {
		t.Errorf("posts = %v", f.posts)
	}
	if err := c.CreateRelease("--x", "n", "b", false); err == nil {
		t.Error("hostile tag")
	}
}

func TestBranchExistsAndCreateBranch(t *testing.T) {
	c, f := newClient(t, map[string]string{
		"repos/acme/gh-mate/git/ref/heads/automated/sync-a": `{"ref":"refs/heads/automated/sync-a"}`,
		"repos/acme/gh-mate/git/ref/heads/automated/sync-b": "HTTP 404",
	})
	if ok, err := c.BranchExists("automated/sync-a"); err != nil || !ok {
		t.Errorf("%v %v", ok, err)
	}
	if ok, err := c.BranchExists("automated/sync-b"); err != nil || ok {
		t.Errorf("%v %v", ok, err)
	}
	f.postFn = func(string) (string, error) { return `{}`, nil }
	if err := c.CreateBranch("automated/sync-b", sha40); err != nil {
		t.Fatal(err)
	}
	if f.posts[0] != `repos/acme/gh-mate/git/refs {"ref":"refs/heads/automated/sync-b","sha":"`+sha40+`"}` {
		t.Errorf("posts = %v", f.posts)
	}
	if err := c.CreateBranch("a b", sha40); err == nil {
		t.Error("hostile branch")
	}
}

func TestCreatePullRequestCanBeReadyForReview(t *testing.T) {
	c, f := newClient(t, nil)
	f.postFn = func(string) (string, error) { return `{"number":3,"head":{"ref":"a"},"base":{"ref":"b"}}`, nil }
	if _, err := c.CreatePullRequest(NewPullRequest{Title: "t", Head: "a", Base: "b", Ready: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.posts[0], `"draft":false`) {
		t.Errorf("posts = %v", f.posts)
	}
}

func TestPullsOfCommit(t *testing.T) {
	c, f := newClient(t, map[string]string{
		"repos/acme/gh-mate/commits/" + sha40 + "/pulls?per_page=100": `[{"number":3,"title":"feat: x","merged_at":"2026-01-01T00:00:00Z","labels":[{"name":"bump/minor"}],"head":{"ref":"feature/proj-1-x"},"base":{"ref":"develop"}},{"number":4,"merged_at":null,"head":{"ref":"a"},"base":{"ref":"develop"}}]`,
	})
	prs, err := c.PullsOfCommit(sha40)
	if err != nil || len(prs) != 2 || !prs[0].Merged || prs[1].Merged || prs[0].Title != "feat: x" || prs[0].Head != "feature/proj-1-x" || len(prs[0].Labels) != 1 || prs[0].Labels[0] != "bump/minor" {
		t.Errorf("%+v %v", prs, err)
	}
	for _, bad := range []string{"", "main", "--x", sha40 + "0", "../x"} {
		if _, err := c.PullsOfCommit(bad); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
	if len(f.calls) != 1 {
		t.Errorf("nothing hostile may reach the API: %v", f.calls)
	}
}

func TestFileLimitIsRaisedOnlyWhereAskedFor(t *testing.T) {
	big := strings.Repeat("a", MaxFileSize+10)
	enc := base64.StdEncoding.EncodeToString([]byte(big))
	c, _ := newClient(t, map[string]string{
		"repos/acme/gh-mate/contents/CHANGELOG.md?ref=main": fmt.Sprintf(`{"type":"file","encoding":"base64","content":%q}`, enc),
	})
	if _, _, err := c.File("CHANGELOG.md", "main"); err == nil {
		t.Error("the default limit must still refuse a big file")
	}
	data, found, err := c.FileUpTo("CHANGELOG.md", "main", MaxChangelogSize)
	if err != nil || !found || len(data) != len(big) {
		t.Errorf("%d %v %v", len(data), found, err)
	}
}

const head40 = "cccccccccccccccccccccccccccccccccccccccc"

func TestPullRequestReadsDraftHeadSHAAndHeadRepo(t *testing.T) {
	c, _ := newClient(t, map[string]string{"repos/acme/gh-mate/pulls/5": `{"number":5,"state":"open","draft":true,"head":{"ref":"feature/x","sha":"` + head40 + `","repo":{"full_name":"acme/gh-mate"}},"base":{"ref":"develop"}}`})
	pr, err := c.PullRequest(5)
	if err != nil {
		t.Fatal(err)
	}
	if !pr.Draft || pr.HeadSHA != head40 || pr.HeadRepo != "acme/gh-mate" {
		t.Errorf("pr = %+v", pr)
	}
	c, _ = newClient(t, map[string]string{"repos/acme/gh-mate/pulls/5": `{"number":5,"head":{"ref":"x","sha":"--upload-pack=x"},"base":{"ref":"develop"}}`})
	if pr, _ := c.PullRequest(5); pr.HeadSHA != "" {
		t.Errorf("a head that is not a full hash must be dropped, got %q", pr.HeadSHA)
	}
}

func TestMergePinsTheHeadAndTheMethod(t *testing.T) {
	c, f := newClient(t, nil)
	if err := c.Merge(7, "squash", head40); err != nil {
		t.Fatal(err)
	}
	want := `repos/acme/gh-mate/pulls/7/merge {"merge_method":"squash","sha":"` + head40 + `"}`
	if len(f.puts) != 1 || f.puts[0] != want {
		t.Errorf("puts = %v, want %s", f.puts, want)
	}
	for _, bad := range []struct {
		n      int
		method string
		sha    string
	}{{0, "squash", head40}, {7, "force", head40}, {7, "", head40}, {7, "squash", ""}, {7, "squash", "abc"}} {
		if err := c.Merge(bad.n, bad.method, bad.sha); err == nil {
			t.Errorf("Merge(%+v) must fail", bad)
		}
	}
	if len(f.puts) != 1 {
		t.Errorf("a refused merge must not reach the API: %v", f.puts)
	}
	f.putErr = errors.New("HTTP 409")
	if err := c.Merge(7, "merge", head40); err == nil || !strings.Contains(err.Error(), "409") {
		t.Errorf("the API refusal must be returned: %v", err)
	}
}

func TestChecksJoinCheckRunsAndStatuses(t *testing.T) {
	c, _ := newClient(t, map[string]string{
		"repos/acme/gh-mate/commits/" + head40 + "/check-runs?per_page=100": `{"total_count":2,"check_runs":[{"name":"build","status":"completed","conclusion":"success"},{"name":"test","status":"in_progress","conclusion":null}]}`,
		"repos/acme/gh-mate/commits/" + head40 + "/status?per_page=100":     `{"total_count":3,"statuses":[{"context":"ci/a","state":"success"},{"context":"ci/b","state":"pending"},{"context":"ci/c","state":"error"}]}`,
	})
	got, err := c.Checks(head40)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"build": "done:success", "test": "open:", "ci/a": "done:success", "ci/b": "open:", "ci/c": "done:failure"}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for _, ch := range got {
		state := "open:"
		if ch.Done {
			state = "done:" + ch.Conclusion
		}
		if want[ch.Name] != state {
			t.Errorf("%s = %s, want %s", ch.Name, state, want[ch.Name])
		}
	}
}

func TestChecksFailClosedWhenTheListIsTruncatedOrTheHashIsBad(t *testing.T) {
	c, _ := newClient(t, map[string]string{
		"repos/acme/gh-mate/commits/" + head40 + "/check-runs?per_page=100": `{"total_count":150,"check_runs":[{"name":"a","status":"completed","conclusion":"success"}]}`,
		"repos/acme/gh-mate/commits/" + head40 + "/status?per_page=100":     `{"total_count":0,"statuses":[]}`,
	})
	if _, err := c.Checks(head40); err == nil {
		t.Error("a partial list of checks must be an error, never a pass")
	}
	if _, err := c.Checks("--x"); err == nil {
		t.Error("a bad hash")
	}
}

func TestReviews(t *testing.T) {
	c, _ := newClient(t, map[string]string{"repos/acme/gh-mate/pulls/7/reviews?per_page=100": `[{"user":{"login":"ann"},"state":"APPROVED","commit_id":"1111111111111111111111111111111111111111","author_association":"MEMBER"},{"user":null,"state":"COMMENTED","commit_id":"not-a-hash"}]`})
	got, err := c.Reviews(7)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].User != "ann" || got[0].State != "APPROVED" || got[1].User != "" ||
		got[0].Commit != strings.Repeat("1", 40) || got[0].Association != "MEMBER" || got[1].Commit != "" {
		t.Errorf("got %+v", got)
	}
	full := "["
	for i := 0; i < 100; i++ {
		if i > 0 {
			full += ","
		}
		full += `{"user":{"login":"u"},"state":"COMMENTED"}`
	}
	c, _ = newClient(t, map[string]string{"repos/acme/gh-mate/pulls/7/reviews?per_page=100": full + "]"})
	if _, err := c.Reviews(7); err == nil {
		t.Error("a full page may hide reviews: it must be an error")
	}
}

func TestPullRequestReadsTheNodeIDOnlyWhenItIsSafe(t *testing.T) {
	c, _ := newClient(t, map[string]string{"repos/acme/gh-mate/pulls/5": `{"number":5,"node_id":"PR_kwDOABC123=","head":{"ref":"x"},"base":{"ref":"develop"}}`})
	if pr, _ := c.PullRequest(5); pr.NodeID != "PR_kwDOABC123=" {
		t.Errorf("NodeID = %q", pr.NodeID)
	}
	c, _ = newClient(t, map[string]string{"repos/acme/gh-mate/pulls/5": `{"number":5,"node_id":"x\"}) { evil","head":{"ref":"x"},"base":{"ref":"develop"}}`})
	if pr, _ := c.PullRequest(5); pr.NodeID != "" {
		t.Errorf("a node id with odd characters must be dropped: %q", pr.NodeID)
	}
}

func TestMarkReadySendsTheNodeIDAsAVariableAndChecksTheResult(t *testing.T) {
	c, _ := newClient(t, nil)
	g := &gqlFake{answer: `{"markPullRequestReadyForReview":{"pullRequest":{"isDraft":false}}}`}
	c = c.WithGraphQL(g)
	if err := c.MarkReady("PR_kwDOABC123="); err != nil {
		t.Fatal(err)
	}
	if len(g.queries) != 1 || !strings.Contains(g.queries[0], "markPullRequestReadyForReview") || strings.Contains(g.queries[0], "PR_kwDOABC123") {
		t.Errorf("the id travels as a variable, never inside the query: %v", g.queries)
	}
	if g.vars[0]["id"] != "PR_kwDOABC123=" {
		t.Errorf("vars = %v", g.vars[0])
	}
	g.answer = `{"markPullRequestReadyForReview":{"pullRequest":{"isDraft":true}}}`
	if err := c.MarkReady("PR_kwDOABC123="); err == nil {
		t.Error("a PR that is still a draft is not ready")
	}
	for _, empty := range []string{
		`{}`,
		`{"markPullRequestReadyForReview":null}`,
		`{"markPullRequestReadyForReview":{"pullRequest":null}}`,
		`{"markPullRequestReadyForReview":{"pullRequest":{}}}`,
	} {
		g.answer = empty
		if err := c.MarkReady("PR_kwDOABC123="); err == nil {
			t.Errorf("an answer that does not confirm the change (%s) is not success", empty)
		}
	}
	g.err = errors.New("boom")
	if err := c.MarkReady("PR_kwDOABC123="); err == nil {
		t.Error("an API error must be returned")
	}
	g.err, g.answer = nil, `{"markPullRequestReadyForReview":{"pullRequest":{"isDraft":false}}}`
	before := len(g.queries)
	for _, bad := range []string{"", "a b", "x\"y", "{evil}"} {
		if err := c.MarkReady(bad); err == nil {
			t.Errorf("MarkReady(%q) must fail", bad)
		}
	}
	if len(g.queries) != before {
		t.Error("a refused id must not reach the API")
	}
	plain, _ := newClient(t, nil)
	if err := plain.MarkReady("PR_kwDOABC123="); err == nil {
		t.Error("without a GraphQL client it must fail, not panic")
	}
}

func TestClosePullRequestRequiresTheAPIToConfirm(t *testing.T) {
	c, f := newClient(t, nil)
	f.patchAnswer = `{"state":"closed"}`
	if err := c.ClosePullRequest(7); err != nil || len(f.patches) != 1 || f.patches[0] != `repos/acme/gh-mate/pulls/7 {"state":"closed"}` {
		t.Errorf("err = %v, patches = %v", err, f.patches)
	}
	for _, answer := range []string{"", `{}`, `{"state":"open"}`} {
		f.patchAnswer = answer
		if err := c.ClosePullRequest(7); err == nil {
			t.Errorf("answer %q is not a confirmation", answer)
		}
	}
	if err := c.ClosePullRequest(0); err == nil {
		t.Error("0 is not a PR")
	}
}

func TestPullCommits(t *testing.T) {
	const path = "repos/acme/gh-mate/pulls/7/commits?per_page=100"
	c, _ := newClient(t, map[string]string{path: `[{"commit":{"message":"feat: a\n\nbody"}},{"commit":{"message":"b"}}]`})
	got, err := c.PullCommits(7)
	if err != nil || len(got) != 2 || got[0] != "feat: a" || got[1] != "b" {
		t.Errorf("got %q %v", got, err)
	}
	full := "[" + strings.Repeat(`{"commit":{"message":"x"}},`, 99) + `{"commit":{"message":"x"}}]`
	c, _ = newClient(t, map[string]string{path: full})
	if _, err := c.PullCommits(7); err == nil {
		t.Error("a full page must be an error: an unread commit is not a pass")
	}
}

// GitHub answers a spent rate limit with 403 too: that is not a refusal.
func TestARateLimitIsNotARefusal(t *testing.T) {
	limited := &api.HTTPError{StatusCode: 403, Headers: http.Header{"X-Ratelimit-Remaining": {"0"}}}
	if protectionRefused(limited) {
		t.Error("a rate limit must be an error")
	}
	if !protectionRefused(&api.HTTPError{StatusCode: 403, Headers: http.Header{}}) {
		t.Error("a plain 403 is a refusal")
	}
}

func filesPage(n, page int) (string, string) {
	var items []string
	for i := 0; i < n; i++ {
		items = append(items, fmt.Sprintf(`{"filename":"f%d-%d"}`, page, i))
	}
	return fmt.Sprintf("repos/acme/app/pulls/7/files?per_page=100&page=%d", page), "[" + strings.Join(items, ",") + "]"
}

func filesClient(t *testing.T, pages map[string]string) (*Client, *fake) {
	f := &fake{t: t, pages: pages}
	c, err := New(f, "acme/app")
	if err != nil {
		t.Fatal(err)
	}
	return c, f
}

func TestPullFilesReadsEveryPageAndBothNamesOfARename(t *testing.T) {
	first, full := filesPage(100, 1)
	c, f := filesClient(t, map[string]string{first: full,
		"repos/acme/app/pulls/7/files?per_page=100&page=2": `[{"filename":"b/new","previous_filename":"a/old"}]`})
	files, err := c.PullFiles(7)
	if err != nil || len(files) != 102 || files[100] != "b/new" || files[101] != "a/old" || len(f.calls) != 2 {
		t.Errorf("%d files, %v, calls %q", len(files), err, f.calls)
	}
}

// GitHub stops at 3000 files without saying so: a partial list is an error.
func TestPullFilesNeverReturnsAPartialList(t *testing.T) {
	pages := map[string]string{}
	for p := 1; p <= 30; p++ {
		path, body := filesPage(100, p)
		pages[path] = body
	}
	c, f := filesClient(t, pages)
	if files, err := c.PullFiles(7); err == nil || files != nil || len(f.calls) != 30 {
		t.Errorf("%d files, %v, %d calls", len(files), err, len(f.calls))
	}

	first, full := filesPage(100, 1)
	for name, pages := range map[string]map[string]string{
		"a page that fails": {first: full, "repos/acme/app/pulls/7/files?per_page=100&page=2": "HTTP 500"},
		"a nameless file":   {first: `[{"status":"added"}]`},
		"null":              {first: `null`},
		"not a list":        {first: `{}`},
	} {
		c, _ := filesClient(t, pages)
		if files, err := c.PullFiles(7); err == nil || files != nil {
			t.Errorf("%s: %q %v", name, files, err)
		}
	}
	c, f = filesClient(t, nil)
	if _, err := c.PullFiles(0); err == nil || len(f.calls) != 0 {
		t.Errorf("number 0: %v %q", err, f.calls)
	}
}

const (
	branchPath = "repos/acme/gh-mate/branches/main"
	rulesPath  = "repos/acme/gh-mate/rules/branches/main?per_page=100"
	noRequired = `{"protection":{"enabled":false,"required_status_checks":{"enforcement_level":"off","contexts":[],"checks":[]}}}`
	planDenied = "HTTP 403 Upgrade to GitHub Pro or make this repository public to enable this feature."
)

func requiredOf(t *testing.T, branch, rules string) ([]Required, error) {
	c, _ := newClient(t, map[string]string{branchPath: branch, rulesPath: rules})
	return c.RequiredChecks("main")
}

func TestRequiredChecksJoinClassicProtectionAndRulesets(t *testing.T) {
	got, err := requiredOf(t,
		`{"protection":{"enabled":true,"required_status_checks":{"enforcement_level":"non_admins","contexts":["build","legacy","any"],"checks":[{"context":"build","app_id":15368},{"context":"any","app_id":-1},{"context":"lint","app_id":null}]}}}`,
		`[{"type":"deletion"},{"type":"pull_request","parameters":{"required_approving_review_count":1}},{"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"build"},{"context":"scan","integration_id":9}]}},{"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"lint"}]}}]`)
	if err != nil {
		t.Fatal(err)
	}
	// The unbound "build" of the ruleset is covered by the bound one.
	want := "[{any 0} {build 15368} {legacy 0} {lint 0} {scan 9}]"
	if fmt.Sprint(got) != want {
		t.Errorf("got %v, want %s", got, want)
	}
}

func TestRequiredChecksAreNoneWhereThePlanHasNoRules(t *testing.T) {
	got, err := requiredOf(t, noRequired, planDenied)
	if err != nil || len(got) != 0 {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestRequiredChecksFailClosed(t *testing.T) {
	var many []string
	for i := 0; i < 100; i++ {
		many = append(many, `{"type":"deletion"}`)
	}
	rule := func(params string) string { return `[{"type":"required_status_checks"` + params + `}]` }
	for name, pages := range map[string][2]string{
		"branch refused":      {"HTTP 403", "[]"},
		"branch plan refused": {planDenied, "[]"},
		"branch missing":      {"HTTP 404", "[]"},
		"no protection":       {`{}`, "[]"},
		"no required list":    {`{"protection":{"enabled":true}}`, "[]"},
		"no checks":           {`{"protection":{"required_status_checks":{"contexts":[]}}}`, "[]"},
		"no contexts":         {`{"protection":{"required_status_checks":{"checks":[]}}}`, "[]"},
		"nameless check":      {`{"protection":{"required_status_checks":{"contexts":[],"checks":[{"context":""}]}}}`, "[]"},
		"odd app":             {`{"protection":{"required_status_checks":{"contexts":[],"checks":[{"context":"a","app_id":-7}]}}}`, "[]"},
		"rules refused":       {noRequired, "HTTP 403 Resource not accessible by personal access token"},
		"rules missing":       {noRequired, "HTTP 404"},
		"rules broken":        {noRequired, "HTTP 500"},
		"rules null":          {noRequired, "null"},
		"rule without type":   {noRequired, `[{}]`},
		"rule without params": {noRequired, rule("")},
		"rule without list":   {noRequired, rule(`,"parameters":{}`)},
		"rule nameless":       {noRequired, rule(`,"parameters":{"required_status_checks":[{}]}`)},
		"full page":           {noRequired, "[" + strings.Join(many, ",") + "]"},
	} {
		c := &fake{t: t, pages: map[string]string{branchPath: pages[0], rulesPath: pages[1]}}
		client, err := New(c, "acme/gh-mate")
		if err != nil {
			t.Fatal(err)
		}
		if got, err := client.RequiredChecks("main"); err == nil {
			t.Errorf("%s: must be an error, got %v", name, got)
		}
	}
	c, f := newClient(t, nil)
	if _, err := c.RequiredChecks("a?b"); err == nil || len(f.calls) != 0 {
		t.Error("a hostile branch must not reach the API")
	}
}

func TestASpentRateLimitIsNotAPlanWithoutRules(t *testing.T) {
	limited := &api.HTTPError{StatusCode: 403, Headers: http.Header{"X-Ratelimit-Remaining": {"0"}}, Message: strings.TrimPrefix(planDenied, "HTTP 403 ")}
	if unavailableInPlan(limited) {
		t.Error("a rate limit must be an error")
	}
}

func TestChecksSayWhichAppReported(t *testing.T) {
	c, _ := newClient(t, map[string]string{
		"repos/acme/gh-mate/commits/" + head40 + "/check-runs?per_page=100": `{"total_count":1,"check_runs":[{"name":"build","status":"completed","conclusion":"success","app":{"id":15368}}]}`,
		"repos/acme/gh-mate/commits/" + head40 + "/status?per_page=100":     `{"total_count":1,"statuses":[{"context":"ci/a","state":"success"}]}`,
	})
	got, err := c.Checks(head40)
	if err != nil || len(got) != 2 || got[0].App != 15368 || got[0].Status || got[1].App != 0 || !got[1].Status {
		t.Errorf("got %+v, %v", got, err)
	}
}

func openPage(n int) string {
	return fmt.Sprintf("repos/acme/gh-mate/pulls?page=%d&per_page=100&state=open", n)
}

func numbered(from, count int) string {
	var prs []string
	for i := range count {
		prs = append(prs, fmt.Sprintf(`{"number":%d,"user":{"login":"alice"}}`, from+i))
	}
	return "[" + strings.Join(prs, ",") + "]"
}

func TestOpenPullRequestsReadsEveryPageOrFails(t *testing.T) {
	c, _ := newClient(t, map[string]string{openPage(1): numbered(1, 100), openPage(2): numbered(101, 2)})
	prs, err := c.OpenPullRequests()
	if err != nil || len(prs) != 102 || prs[101].Number != 102 || prs[0].Author != "alice" {
		t.Errorf("%d prs, err = %v", len(prs), err)
	}

	endless := map[string]string{}
	for n := 1; n <= 11; n++ {
		endless[openPage(n)] = numbered(n*100, 100)
	}
	for name, pages := range map[string]map[string]string{
		"a failed second page": {openPage(1): numbered(1, 100), openPage(2): "HTTP 500"},
		"not a list":           {openPage(1): "null"},
		"no number":            {openPage(1): `[{}]`},
		"too many":             endless,
	} {
		c, _ := newClient(t, pages)
		if prs, err := c.OpenPullRequests(); err == nil || prs != nil {
			t.Errorf("%s: %d prs, err = %v", name, len(prs), err)
		}
	}
}
