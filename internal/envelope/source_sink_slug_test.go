package envelope

import (
	"math/rand"
	"regexp"
	"testing"
)

func TestIsSourceSinkSlugMatchesRegexp(t *testing.T) {
	reference := regexp.MustCompile(`^[a-z][a-z0-9_.:-]*$`)
	cases := []string{
		"", "a", "z", "A", "0", "_", "-", ".", ":", "ab", "a0", "a_b", "a.b", "a:b", "a-b",
		"aB", "a b", "a\n", "\na", "a\x00", "é", "aé", "aÿ", "a/b", "a+b", "a@b", "a`", "a{", "a~",
		"slack.post", "fs:write", "tool-call_9", "git.push:remote", "a\xff", "\xffa",
	}
	alphabet := []byte("abyzABZ0189_.:-/ @`{[\n\x00\x7f\xc3\xa9\xff")
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 20000; i++ {
		n := rng.Intn(8)
		buf := make([]byte, n)
		for j := range buf {
			buf[j] = alphabet[rng.Intn(len(alphabet))]
		}
		cases = append(cases, string(buf))
	}
	for c := 0; c < 256; c++ {
		cases = append(cases, string([]byte{byte(c)}), "a"+string([]byte{byte(c)}))
	}
	for _, sink := range cases {
		if got, want := isSourceSinkSlug(sink), reference.MatchString(sink); got != want {
			t.Fatalf("isSourceSinkSlug(%q) = %v, regexp says %v", sink, got, want)
		}
	}
}

func BenchmarkValidateSourceSinks(b *testing.B) {
	sinks := []string{"slack.post", "fs:write", "git.push", "net.fetch", "shell.exec", "mail.send", "model.call", "tool-call_9", "browser.open"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		var v verr
		validateSourceSinks(&v, "sinks", sinks)
	}
}
