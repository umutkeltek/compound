package ask

import "testing"

func TestPlainQuestionsAboutNotesAndTheFolderNameTheRightCommand(t *testing.T) {
	_, m := testMatcher(t)
	cases := []struct{ question, want string }{
		{"save a note for next time", "handoff.write"},
		{"where is compound's folder", "home.where"},
		{"where does compound keep its files", "home.where"},
		{"where is the compound home", "home.where"},
		{"remember this decision for next time", "rules.add"},
	}
	for _, tc := range cases {
		got := m.Match(tc.question)
		if !got.Hit() || got.Best.ID != tc.want {
			t.Errorf("%q: want %s, got %+v (terms %v)", tc.question, tc.want, got.Top, got.Terms)
		}
	}
}
