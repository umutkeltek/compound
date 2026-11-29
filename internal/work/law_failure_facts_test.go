package work

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
)

type lawFailureShape struct {
	timeout        bool
	failedPackage  string
	failedTests    []string
	messages       []string
	passedPackages []string
}

func lawGenerateFailureShape(c *lawCase) lawFailureShape {
	shape := lawFailureShape{timeout: c.coin(), failedPackage: "example/" + c.token(1, 8)}
	seen := map[string]bool{}
	for n := 1 + c.rng.IntN(3); n > 0; n-- {
		name := "Test" + strings.ToUpper(c.token(1, 1)) + c.token(1, 8)
		name = strings.ReplaceAll(name, "-", "_")
		if !seen[name] {
			seen[name] = true
			shape.failedTests = append(shape.failedTests, name)
		}
	}
	sort.Strings(shape.failedTests)
	for n := c.rng.IntN(3); n > 0; n-- {
		shape.messages = append(shape.messages, "law_test.go:"+fmt.Sprint(10+c.rng.IntN(90))+": want "+c.token(1, 6)+" got "+c.token(1, 6))
	}
	for n := c.rng.IntN(3); n > 0; n-- {
		shape.passedPackages = append(shape.passedPackages, "example/"+c.token(1, 8))
	}
	return shape
}

func lawSeconds(c *lawCase) string {
	return fmt.Sprintf("%d.%03ds", c.rng.IntN(700), c.rng.IntN(1000))
}

func lawSpaces(c *lawCase) string {
	return c.pick(" ", " ", "  ", "\t ")
}

func lawRenderFailure(c *lawCase, shape lawFailureShape) string {
	var lines []string
	for _, pkg := range shape.passedPackages {
		lines = append(lines, "ok"+lawSpaces(c)+pkg+lawSpaces(c)+lawSeconds(c))
	}
	hostRoot := c.pick("/home/example/work/", "/Users/example/src/", "/tmp/build-"+c.hex(6)+"/")
	if !shape.timeout {
		for _, test := range shape.failedTests {
			lines = append(lines, "--- FAIL: "+test+" ("+lawSeconds(c)+")")
			for _, message := range shape.messages {
				lines = append(lines, "    "+lawSpaces(c)+message)
			}
		}
		lines = append(lines, "FAIL", "FAIL\t"+shape.failedPackage+"\t"+lawSeconds(c))
		return strings.Join(lines, "\n") + "\n"
	}
	limit := fmt.Sprintf("%dm0s", 1+c.rng.IntN(30))
	lines = append(lines, "panic: test timed out after "+limit, "running tests:")
	for _, test := range shape.failedTests {
		lines = append(lines, "\t\t"+test+" ("+limit+")")
	}
	for _, test := range shape.failedTests {
		suffix := c.pick("", ", "+fmt.Sprint(1+c.rng.IntN(9))+" minutes", ", locked to thread")
		lines = append(lines,
			fmt.Sprintf("goroutine %d [chan receive%s]:", 1+c.rng.IntN(5000), suffix),
			fmt.Sprintf("%s.%s(0xc%09x)", shape.failedPackage, test, c.rng.IntN(1<<30)),
			fmt.Sprintf("\t%s%s/law_test.go:%d +0x%x", hostRoot, shape.failedPackage, 10+c.rng.IntN(90), c.rng.IntN(4096)),
			fmt.Sprintf("testing.tRunner(0xc%09x, 0x%x)", c.rng.IntN(1<<30), c.rng.IntN(1<<20)),
			fmt.Sprintf("\t%sgo/src/testing/testing.go:%d +0x%x", hostRoot, 1000+c.rng.IntN(900), c.rng.IntN(4096)),
			fmt.Sprintf("created by testing.(*T).Run in goroutine %d", 1+c.rng.IntN(50)),
			fmt.Sprintf("\t%sgo/src/testing/testing.go:%d +0x%x", hostRoot, 1000+c.rng.IntN(900), c.rng.IntN(4096)),
		)
	}
	lines = append(lines, "FAIL\t"+shape.failedPackage+"\t"+lawSeconds(c))
	return strings.Join(lines, "\n") + "\n"
}

func TestLaw_ProofFailureFacts_HostAndTimingNoiseNeverChangesIdentity(t *testing.T) {
	c := lawStart(t)
	runErr := errors.New("exit status 1")
	for i := 0; i < c.iterations(400); i++ {
		shape := lawGenerateFailureShape(c)
		first := lawRenderFailure(c, shape)
		second := lawRenderFailure(c, shape)
		firstFacts := ProofFailureFacts("go-test", []byte(first), runErr)
		secondFacts := ProofFailureFacts("go-test", []byte(second), runErr)
		if len(firstFacts) == 0 || !slices.Equal(firstFacts, secondFacts) {
			c.fatalf("same failure rendered on two hosts/runs gave different identities\n--- first\n%s--- second\n%s--- facts %v vs %v", first, second, firstFacts, secondFacts)
		}
		other := shape
		other.failedTests = append(slices.Clone(shape.failedTests), "TestLawExtra"+strings.ReplaceAll(c.token(1, 6), "-", "_"))
		if otherFacts := ProofFailureFacts("go-test", []byte(lawRenderFailure(c, other)), runErr); slices.Equal(firstFacts, otherFacts) {
			c.fatalf("an extra failing test %s did not change the failure identity of\n%s", other.failedTests[len(other.failedTests)-1], first)
		}
	}
}
