package tags

import "testing"

func TestNormalize(t *testing.T) {
	got, err := Normalize([]string{" Profile.XHS ", "login.xhs", "profile.xhs"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"login.xhs", "profile.xhs"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("unexpected tags: %v", got)
	}
}

func TestNormalizeRejectsInvalidTag(t *testing.T) {
	if _, err := Normalize([]string{"profile xhs"}); err == nil {
		t.Fatal("expected invalid tag error")
	}
}

func TestMatchAll(t *testing.T) {
	if !MatchAll([]string{"profile.xhs", "login.xhs"}, []string{"profile.xhs"}) {
		t.Fatal("expected tags to match")
	}
	if MatchAll([]string{"profile.xhs"}, []string{"login.xhs"}) {
		t.Fatal("expected tags not to match")
	}
}
