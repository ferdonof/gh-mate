package version

import "testing"

func TestParse(t *testing.T) {
	ok := map[string]Version{"1.4.0": {1, 4, 0}, "0.1.0": {0, 1, 0}, "10.20.30": {10, 20, 30}}
	for s, want := range ok {
		got, err := Parse(s)
		if err != nil || got != want {
			t.Errorf("%q: got %v, %v", s, got, err)
		}
	}
	for _, s := range []string{"", "1.4", "1.4.0.1", "v1.4.0", "01.2.3", "1.02.3", "1.2.03", "1.2.3-rc1", "1.2.3+b", "a.b.c", "-1.2.3", "1.2.3 ", "1..3"} {
		if v, err := Parse(s); err == nil {
			t.Errorf("%q: expected an error, got %v", s, v)
		}
	}
}

func TestStringAndBump(t *testing.T) {
	v := Version{1, 4, 7}
	if v.String() != "1.4.7" {
		t.Error(v.String())
	}
	cases := []struct {
		kind string
		want Version
	}{
		{"major", Version{2, 0, 0}},
		{"minor", Version{1, 5, 0}},
		{"patch", Version{1, 4, 8}},
	}
	for _, c := range cases {
		got, err := v.Bump(c.kind)
		if err != nil || got != c.want {
			t.Errorf("%s: got %v, %v", c.kind, got, err)
		}
	}
	if _, err := v.Bump("huge"); err == nil {
		t.Error("expected an error for an unknown increment")
	}
}

func TestLess(t *testing.T) {
	if !(Version{1, 2, 3}).Less(Version{1, 2, 4}) || !(Version{1, 9, 9}).Less(Version{2, 0, 0}) || (Version{2, 0, 0}).Less(Version{1, 9, 9}) {
		t.Error("ordering is wrong")
	}
	if (Version{1, 2, 3}).Less(Version{1, 2, 3}) {
		t.Error("equal versions are not less")
	}
	if !(Version{1, 9, 0}).Less(Version{1, 10, 0}) {
		t.Error("comparison must be numeric, not textual")
	}
}

func TestLatest(t *testing.T) {
	tags := []string{"billing/1.4.0", "billing/1.10.0", "billing/1.9.0", "mailController/9.0.0", "billing/notes", "billing/1.5", "other/billing/2.0.0", "1.2.3"}
	v, ok := Latest("billing/", tags)
	if !ok || v != (Version{1, 10, 0}) {
		t.Errorf("billing: got %v %v", v, ok)
	}
	if v, ok := Latest("mailController/", tags); !ok || v != (Version{9, 0, 0}) {
		t.Errorf("mailController: got %v %v", v, ok)
	}
	if _, ok := Latest("reportworker/", tags); ok {
		t.Error("a service without tags has no latest version")
	}
	if v, ok := Latest("", tags); !ok || v != (Version{1, 2, 3}) {
		t.Errorf("single-version repository: got %v %v", v, ok)
	}
	if _, ok := Latest("billing/", nil); ok {
		t.Error("no tags")
	}
}
