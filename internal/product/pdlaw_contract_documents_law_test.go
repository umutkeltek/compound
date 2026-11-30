package product

import (
	"reflect"
	"strings"
	"testing"
)

var pdlawSecondDocuments = []string{
	"project:\n  slug: other\n",
	"schema_version: 1\n",
	"just text\n",
	"12\n",
	"true\n",
	"null\n",
	"~\n",
	"''\n",
	"{}\n",
	"[]\n",
	"- a\n- b\n",
	curatedContract,
	"project:\n  slug: [\n",
	"\tbroken: yes\n",
	"# a note only\n",
	"\n",
	"   \n",
	"",
}

func pdlawGeneratedSecondDocument(c *pdlawCase) string {
	lines := make([]string, 0, 3)
	for i := 1 + c.intN(3); i > 0; i-- {
		lines = append(lines, c.token(1, 8)+": "+c.pick(c.token(1, 8), "folded text", "[a, b]", "{x: 1}", "|-\n      folded block", c.text()))
	}
	return strings.Join(lines, "\n") + "\n"
}

func TestLaw_ProjectContract_MoreThanOneDocumentIsRefused(t *testing.T) {
	c := pdlawStart(t)
	path := writeContract(t, "project.yaml", curatedContract)
	one, err := LoadProjectContractBundle(path, "")
	if err != nil || one.Product.ID == "" {
		t.Fatalf("the one-document contract must load: %v", err)
	}
	loaded := 0
	for _, wrap := range [][2]string{{"", ""}, {"", "\n"}, {"---\n", "\n"}, {"\n\n---\n", "\n# end note\n"}, {"", "\n...\n"}, {"", "\n...\n# after the end marker\n"}, {"", "\n\n\n"}, {"", "\n  \n"}} {
		pdlawWrite(t, path, []byte(wrap[0]+curatedContract+wrap[1]))
		before := pdlawRead(t, path)
		got, err := LoadProjectContractBundle(path, "")
		if err != nil || !reflect.DeepEqual(got, one) {
			t.Fatalf("the same single document wrapped in %q %q loaded differently (err=%v, equal=%t)", wrap[0], wrap[1], err, reflect.DeepEqual(got, one))
		}
		if string(pdlawRead(t, path)) != string(before) {
			t.Fatalf("loading a contract changed its bytes")
		}
		loaded++
	}
	refused := 0
	separators := []string{"---\n", "--- \n", "--- # second\n", "--- ", "\n...\n---\n"}
	for _, sep := range separators {
		for _, second := range pdlawSecondDocuments {
			pdlawWrite(t, path, []byte(curatedContract+"\n"+sep+second))
			before := pdlawRead(t, path)
			got, err := LoadProjectContractBundle(path, "")
			if string(pdlawRead(t, path)) != string(before) {
				t.Fatalf("reading a contract changed its bytes")
			}
			if err == nil {
				t.Fatalf("a contract with a second document %q after %q loaded as product %q; a contract is exactly one document, so a document start is refused even when nothing follows it", second, sep, got.Product.ID)
			}
			refused++
		}
	}
	for i := 0; i < c.iterations(300); i++ {
		pdlawWrite(t, path, []byte(curatedContract+"\n"+c.pick(separators...)+pdlawGeneratedSecondDocument(c)))
		if got, err := LoadProjectContractBundle(path, ""); err == nil {
			t.Fatalf("sample %d: a contract with a second generated document loaded as product %q", i, got.Product.ID)
		}
	}
	if refused != 5*len(pdlawSecondDocuments) || loaded != 8 {
		t.Fatalf("the tables exercised refused=%d loaded=%d", refused, loaded)
	}
}
