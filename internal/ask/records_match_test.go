package ask

import "testing"

func TestRecordsQuestionsNameTheRecordsCommand(t *testing.T) {
	_, m := testMatcher(t)
	cases := []struct{ question, want string }{
		{"what does compound record", "records.show"},
		{"what does Compound record about my work?", "records.show"},
		{"does compound save the text of my documents", "records.show"},
		{"keep less", "records.light"},
		{"how do I make compound keep less", "records.light"},
	}
	for _, tc := range cases {
		got := m.Match(tc.question)
		if !got.Hit() || got.Best.ID != tc.want {
			t.Errorf("%q: want %s, got %+v (terms %v)", tc.question, tc.want, got.Top, got.Terms)
		}
	}
}
