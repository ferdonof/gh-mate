package ghapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
)

// fake serves canned JSON by exact request path; an unexpected path fails the
// test, so a wrong or unescaped URL cannot slip through.
type fake struct {
	t     *testing.T
	pages map[string]string
	calls []string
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
		return &api.HTTPError{StatusCode: code, Message: "stub"}
	}
	return json.Unmarshal([]byte(body), resp)
}

func newClient(t *testing.T, pages map[string]string) (*Client, *fake) {
	f := &fake{t: t, pages: pages}
	c, err := New(f, "acme/gh-flow")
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
		"repos/acme/gh-flow/pulls/7": `{"number":7,"state":"open","head":{"ref":"feature/proj-1-x"},"base":{"ref":"develop"},"labels":[{"name":"bug"},{"name":"release-type/minor"}]}`,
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
	c, _ := newClient(t, map[string]string{"repos/acme/gh-flow/pulls/8": `{"number":8,"state":"closed","merged":true,"head":{"ref":"a"},"base":{"ref":"b"}}`})
	pr, err := c.PullRequest(8)
	if err != nil || pr.State != "closed" || !pr.Merged {
		t.Errorf("got %+v, %v", pr, err)
	}
}

func TestPullRequestForBranch(t *testing.T) {
	path := "repos/acme/gh-flow/pulls?head=acme%3Afeature%2Fproj-1-x&per_page=100&state=open"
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
	content := "[flow]\n    main = master\n"
	enc := base64.StdEncoding.EncodeToString([]byte(content))
	enc = enc[:10] + "\n" + enc[10:] // the API wraps lines
	path := "repos/acme/gh-flow/contents/.gh-flow?ref=develop"
	c, _ := newClient(t, map[string]string{path: fmt.Sprintf(`{"type":"file","encoding":"base64","size":%d,"content":%q}`, len(content), enc)})
	data, found, err := c.File(".gh-flow", "develop")
	if err != nil || !found || string(data) != content {
		t.Fatalf("got %q %v %v", data, found, err)
	}

	c, _ = newClient(t, map[string]string{path: "HTTP 404"})
	if data, found, err := c.File(".gh-flow", "develop"); err != nil || found || data != nil {
		t.Errorf("404 means not found: %q %v %v", data, found, err)
	}

	c, _ = newClient(t, map[string]string{path: "HTTP 500"})
	if _, _, err := c.File(".gh-flow", "develop"); err == nil {
		t.Error("a server error must be an error, never a missing file")
	}

	c, _ = newClient(t, map[string]string{path: `[{"name":"a"}]`})
	if _, _, err := c.File(".gh-flow", "develop"); err == nil {
		t.Error("a directory is not a file")
	}

	c, _ = newClient(t, map[string]string{path: `{"type":"file","encoding":"none","content":""}`})
	if _, _, err := c.File(".gh-flow", "develop"); err == nil {
		t.Error("an unexpected encoding must fail")
	}

	big := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", MaxFileSize+1)))
	c, _ = newClient(t, map[string]string{path: fmt.Sprintf(`{"type":"file","encoding":"base64","size":%d,"content":%q}`, MaxFileSize+1, big)})
	if _, _, err := c.File(".gh-flow", "develop"); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("a huge file must be refused: %v", err)
	}

	c, _ = newClient(t, map[string]string{path: `{"type":"file","encoding":"base64","size":3,"content":"!!!not base64!!!"}`})
	if _, _, err := c.File(".gh-flow", "develop"); err == nil {
		t.Error("invalid base64 must fail")
	}
}

func TestFileRefusesHostileRefsAndPaths(t *testing.T) {
	c, f := newClient(t, map[string]string{})
	for _, ref := range []string{"", "a b", "x&ref=y", "--x", "a\nb"} {
		if _, _, err := c.File(".gh-flow", ref); err == nil {
			t.Errorf("ref %q: expected an error", ref)
		}
	}
	for _, p := range []string{"", "../x", "/etc/passwd", "a?b", ".gh-flow#x"} {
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
		"repos/acme/gh-flow/git/matching-refs/tags/billing/": `[{"ref":"refs/tags/billing/1.4.0"},{"ref":"refs/tags/billing/1.5.0"}]`,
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
	c, f := newClient(t, map[string]string{"repos/acme/gh-flow/git/matching-refs/tags/": refs("", 0, 130)})
	tags, err := c.Tags("")
	if err != nil || len(tags) != 130 {
		t.Fatalf("got %d tags, %v", len(tags), err)
	}
	if len(f.calls) != 1 || strings.Contains(f.calls[0], "page") {
		t.Errorf("calls = %v", f.calls)
	}
}

func TestTagsFailClosed(t *testing.T) {
	c, _ := newClient(t, map[string]string{"repos/acme/gh-flow/git/matching-refs/tags/billing/": "HTTP 500"})
	if _, err := c.Tags("billing/"); err == nil {
		t.Error("an API error must not look like 'no tags'")
	}

	c, _ = newClient(t, map[string]string{"repos/acme/gh-flow/git/matching-refs/tags/": refs("", 0, MaxTags+1)})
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
		"repos/acme/gh-flow/git/matching-refs/tags/billing/": `[{"ref":"refs/heads/billing/1.4.0"},{"ref":"refs/tags/billing/1.5.0"}]`,
	})
	tags, err := c.Tags("billing/")
	if err != nil || len(tags) != 1 || tags[0] != "billing/1.5.0" {
		t.Errorf("only refs/tags/ entries count: %v %v", tags, err)
	}
}
