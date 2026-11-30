package harness

import (
	"bytes"
	"sort"
	"strings"
	"testing"
)

type hnlawTOMLLine struct {
	body       string
	term       string
	table      string
	arrayTable bool
	opaque     bool
	header     bool
	key        string
	spelling   string
	lead       string
	valueText  string
	comment    string
}

type hnlawTOMLDoc struct {
	bom   bool
	lines []hnlawTOMLLine
}

func (d hnlawTOMLDoc) bytes() []byte {
	var b strings.Builder
	for i, line := range d.lines {
		if i == 0 && d.bom {
			b.WriteString(tomlUTF8BOM)
		}
		b.WriteString(line.body)
		b.WriteString(line.term)
	}
	return []byte(b.String())
}

type hnlawTOMLGen struct {
	c    *hnlawCase
	term string
	doc  hnlawTOMLDoc
}

func (g *hnlawTOMLGen) add(line hnlawTOMLLine) {
	line.term = g.term
	g.doc.lines = append(g.doc.lines, line)
}

func (g *hnlawTOMLGen) literal() string {
	switch g.c.rng.IntN(5) {
	case 0:
		return "true"
	case 1:
		return "42"
	case 2:
		return `"has # hash"`
	case 3:
		return `'literal # too'`
	}
	return `"` + g.c.token(0, 6) + `"`
}

func (g *hnlawTOMLGen) assignment(table string, arrayTable bool, key string) {
	lead := g.c.pick("", "", "  ", "\t")
	eq := g.c.pick(" = ", "=", "  =  ", " =\t")
	value := g.literal()
	comment := ""
	if g.c.coin() {
		comment = g.c.pick("  # keep me", "\t#tight", " # says \"x\" and 'y'", " #")
	}
	g.add(hnlawTOMLLine{body: lead + key + eq + value + comment, table: table, arrayTable: arrayTable, key: key, spelling: "bare", lead: lead, valueText: value, comment: comment})
}

func (g *hnlawTOMLGen) scope(table string, arrayTable bool, keys []string) {
	for n := g.c.rng.IntN(5); n > 0; n-- {
		meta := hnlawTOMLLine{table: table, arrayTable: arrayTable}
		switch g.c.rng.IntN(9) {
		case 0:
			meta.body = ""
			g.add(meta)
		case 1:
			meta.body = g.c.pick("# note", "# approval_policy = \"commented\"", "  # [features]")
			g.add(meta)
		case 2, 3:
			g.assignment(table, arrayTable, keys[g.c.rng.IntN(len(keys))])
		case 4:
			key := keys[g.c.rng.IntN(len(keys))]
			meta.body = g.c.pick(`"`+key+`" = 1`, `'`+key+`'="x"`)
			meta.key, meta.spelling = key, "quoted"
			g.add(meta)
		case 5:
			if table == "" {
				dotted := [][2]string{
					{"features.guardian_approval = true", "features.guardian_approval"},
					{"features . depth=3", "features.depth"},
					{"projects.trust_level = \"x\"", "projects.trust_level"},
				}[g.c.rng.IntN(3)]
				meta.body, meta.key, meta.spelling = dotted[0], dotted[1], "dotted"
				g.add(meta)
			}
		case 6:
			meta.body = "ports = [1, 2] # [x]"
			g.add(meta)
		case 7:
			meta.body = "list = ["
			g.add(meta)
			inner := hnlawTOMLLine{table: table, arrayTable: arrayTable, opaque: true}
			for m := 1 + g.c.rng.IntN(2); m > 0; m-- {
				inner.body = g.c.pick(`  "approval_policy = 1",`, `  "[features]",`, `  2,`)
				g.add(inner)
			}
			inner.body = "]"
			g.add(inner)
		case 8:
			meta.body = `text = """`
			g.add(meta)
			inner := hnlawTOMLLine{table: table, arrayTable: arrayTable, opaque: true}
			for m := 1 + g.c.rng.IntN(2); m > 0; m-- {
				inner.body = g.c.pick("plain words", "[features]", keys[g.c.rng.IntN(len(keys))]+` = "inside"`)
				g.add(inner)
			}
			inner.body = `"""`
			g.add(inner)
		}
	}
}

func (g *hnlawTOMLGen) header(name string, arrayTable bool) {
	open, close := "[", "]"
	if arrayTable {
		open, close = "[[", "]]"
	}
	body := open + g.c.pick(name, " "+name+" ") + close + g.c.pick("", "", " # header note")
	g.add(hnlawTOMLLine{body: body, table: name, arrayTable: arrayTable, header: true})
}

func hnlawGenTOML(c *hnlawCase) hnlawTOMLDoc {
	g := &hnlawTOMLGen{c: c, term: c.pick("\n", "\n", "\r\n")}
	g.doc.bom = c.rng.IntN(3) == 0
	g.scope("", false, []string{"approval_policy", "sandbox_mode", "model"})
	tables := []struct {
		name       string
		arrayTable bool
		keys       []string
	}{
		{"features", false, []string{"guardian_approval", "depth", "web"}},
		{"features", true, []string{"guardian_approval", "depth"}},
		{"profiles", true, []string{"guardian_approval", "approval_policy"}},
		{"projects", false, []string{"trust_level", "approval_policy"}},
	}
	for _, i := range c.rng.Perm(len(tables)) {
		if c.coin() {
			continue
		}
		t := tables[i]
		g.header(t.name, t.arrayTable)
		g.scope(t.name, t.arrayTable, t.keys)
	}
	if len(g.doc.lines) > 0 && g.doc.lines[len(g.doc.lines)-1].body != "" && c.rng.IntN(4) == 0 {
		g.doc.lines[len(g.doc.lines)-1].term = ""
	}
	g.doc.bom = g.doc.bom && len(g.doc.lines) > 0
	return g.doc
}

func hnlawOwnedTOMLSettings(c *hnlawCase) map[string]any {
	candidates := []string{"approval_policy", "sandbox_mode", "features.guardian_approval", "features.depth"}
	settings := map[string]any{}
	for _, path := range candidates {
		if !c.coin() {
			continue
		}
		switch path {
		case "features.guardian_approval":
			settings[path] = c.coin()
		case "features.depth":
			settings[path] = c.rng.IntN(100)
		default:
			settings[path] = c.pick("never", "on-request", "has # hash", "quote\"back\\slash", "line\nbreak", "tab\tand\u007fdel", "has \"\"\" triple")
		}
	}
	if len(settings) == 0 {
		settings["approval_policy"] = "never"
	}
	return settings
}

func hnlawExpectTOMLEdit(c *hnlawCase, doc hnlawTOMLDoc, owned []ownedTOMLKey) ([]byte, string) {
	lines := append([]hnlawTOMLLine(nil), doc.lines...)
	for _, k := range owned {
		bare := 0
		for _, line := range lines {
			if line.header || line.arrayTable {
				continue
			}
			if line.opaque && line.table == k.Table && hnlawLooksLikeAssignment(line.body, k.Key) {
				return nil, "ambiguous " + k.Path
			}
			if line.opaque {
				continue
			}
			if line.table == k.Table && line.key == k.Key && line.spelling == "quoted" {
				return nil, "quoted " + k.Path
			}
			if line.table == "" && k.Table != "" && line.key == k.Path && line.spelling == "dotted" {
				return nil, "dotted " + k.Path
			}
			if line.table == k.Table && line.key == k.Key && line.spelling == "bare" {
				bare++
			}
		}
		if bare > 1 {
			return nil, "ambiguous " + k.Path
		}
	}
	terminator := "\n"
	for _, line := range lines {
		if line.term != "" {
			terminator = line.term
			break
		}
	}
	for _, k := range owned {
		value, err := formatTOMLScalar(k.Path, k.Value)
		if err != nil {
			c.fatalf("format %s: %v", k.Path, err)
		}
		found := -1
		for i, line := range lines {
			if !line.opaque && !line.header && !line.arrayTable && line.table == k.Table && line.key == k.Key && line.spelling == "bare" {
				found = i
			}
		}
		fresh := hnlawTOMLLine{body: k.Key + " = " + value, term: terminator, table: k.Table, key: k.Key, spelling: "bare", valueText: value}
		if found >= 0 {
			if strings.TrimSpace(lines[found].valueText) == value {
				continue
			}
			line := lines[found]
			line.body = line.lead + k.Key + " = " + value + line.comment
			line.valueText = value
			lines[found] = line
			continue
		}
		if k.Table == "" {
			lines = append([]hnlawTOMLLine{fresh}, lines...)
			continue
		}
		headerAt, arrayOnly := -1, false
		for i, line := range lines {
			if line.header && line.table == k.Table {
				if !line.arrayTable && headerAt < 0 {
					headerAt = i
				}
				if line.arrayTable {
					arrayOnly = true
				}
			}
		}
		if headerAt >= 0 {
			if lines[headerAt].term == "" {
				lines[headerAt].term = terminator
			}
			lines = append(lines[:headerAt+1], append([]hnlawTOMLLine{fresh}, lines[headerAt+1:]...)...)
			continue
		}
		if arrayOnly {
			return nil, "array-only table " + k.Table
		}
		if len(lines) > 0 && lines[len(lines)-1].term == "" {
			lines[len(lines)-1].term = terminator
		}
		lines = append(lines, hnlawTOMLLine{body: "[" + k.Table + "]", term: terminator, table: k.Table, header: true}, fresh)
	}
	return hnlawTOMLDoc{bom: doc.bom, lines: lines}.bytes(), ""
}

func hnlawLooksLikeAssignment(body, key string) bool {
	trimmed := strings.TrimLeft(body, " \t")
	if !strings.HasPrefix(trimmed, key) {
		return false
	}
	return strings.HasPrefix(strings.TrimLeft(trimmed[len(key):], " \t"), "=")
}

func TestLaw_TOMLOwnedKeys_EditMatchesReferenceAndIsIdempotent(t *testing.T) {
	c := hnlawStart(t)
	refusals := map[string]int{}
	for iter := 0; iter < c.iterations(600); iter++ {
		doc := hnlawGenTOML(c)
		before := doc.bytes()
		owned, err := parseOwnedTOMLKeys(hnlawOwnedTOMLSettings(c))
		if err != nil {
			c.fatalf("iter %d parse owned: %v", iter, err)
		}
		want, refusal := hnlawExpectTOMLEdit(c, doc, owned)
		got, err := applyOwnedTOMLKeys(before, owned)
		if refusal != "" {
			refusals[strings.Fields(refusal)[0]]++
			if err == nil {
				c.fatalf("iter %d: edit succeeded, want refusal (%s)\ninput:\n%q\noutput:\n%q", iter, refusal, before, got)
			}
			continue
		}
		if err != nil {
			c.fatalf("iter %d: edit refused (%v), want success\ninput:\n%q", iter, err, before)
		}
		if !bytes.Equal(got, want) {
			c.fatalf("iter %d: edit differs from the reference\ninput:\n%q\ngot:\n%q\nwant:\n%q", iter, before, got, want)
		}
		again, err := applyOwnedTOMLKeys(got, owned)
		if err != nil || !bytes.Equal(again, got) {
			c.fatalf("iter %d: second edit is not a no-op (err=%v)\nfirst:\n%q\nsecond:\n%q", iter, err, got, again)
		}
	}
	var kinds []string
	for kind := range refusals {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	if len(kinds) < 4 {
		c.fatalf("generator reached only refusal kinds %v; the law needs quoted, dotted, ambiguous and array-only cases", kinds)
	}
}
