package mem

import "testing"

func TestNamedQueryCoversRequestedFields(t *testing.T) {
	s := newStore(t)
	_, err := s.RegisterEntity(Entity{Slug: "product:cloudbell", Kind: "product", Aliases: []string{"cloud_bell_mobile"}}, t0)
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range []Claim{
		{ID: "other", Entity: "product:cloudbell-pro", Predicate: "surfaces", Object: "App Store ID 1234561 Cloud Bell git@code.example:other/app"},
		{ID: "channel", Entity: "product:cloud_bell", Predicate: "channels", Object: "Cloud Bell App Store ID and git repo requests"},
		{ID: "bundle", Entity: "product:cloudbell", Predicate: "surfaces", Object: "bundle:example.cloudbell"},
		{ID: "id", Entity: "product:cloud-bell", Predicate: "release_cycle", Object: "Live id1234562"},
		{ID: "repo", Entity: "product:cloud_bell_mobile", Predicate: "surfaces", Object: "git@code.example:example/CloudBell.git"},
		{ID: "hidden", Entity: "product:cloudbell", Predicate: "surfaces", Object: "appstore:1111111", Visibility: "retired"},
	} {
		c.Seq = int64(i + 1)
		if err := appendJSONL(s.claimsLog(), c); err != nil {
			t.Fatal(err)
		}
	}
	for q, want := range map[string][]string{
		"Cloud Bell App Store id and git repo": {"id", "repo"},
		"CloudBell bundle identifier":          {"bundle"},
		"Cloud Bell App Store id 1234561":      {"other"},
	} {
		rows, err := s.QueryBreadthReadOnly(q, len(want), &LexicalEngine{})
		if err != nil || len(rows) != len(want) {
			t.Fatalf("%q: %v %v", q, rows, err)
		}
		for i, id := range want {
			if rows[i].ID != id {
				t.Errorf("%q got %s at %d, want %s", q, rows[i].ID, i, id)
			}
		}
	}
}

func TestProductReferenceOnlyShowsTheRequestedListing(t *testing.T) {
	s := newStore(t)
	for i, c := range []Claim{
		{ID: "private", Entity: "product:quill", Predicate: "surfaces", Object: "appstore:1234561", Visibility: "private"},
		{ID: "other", Entity: "product:quill-pro", Predicate: "surfaces", Object: "appstore:1234562", Visibility: "operational"},
		{ID: "live", Entity: "product:quill", Predicate: "surfaces", Object: "appstore:1234563,/tmp/unrequested/path", Visibility: "contextual"},
	} {
		c.Seq = int64(i + 1)
		if err := appendJSONL(s.claimsLog(), c); err != nil {
			t.Fatal(err)
		}
	}
	refs, err := s.ProductReferences("Quill App Store id")
	if err != nil || len(refs) != 1 || refs[0].ClaimID != "live" || refs[0].Value != "appstore:1234563" {
		t.Fatalf("unrelated content in product answer: %+v %v", refs, err)
	}
}
