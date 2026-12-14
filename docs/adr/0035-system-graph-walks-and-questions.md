# ADR-0035: The system graph walks the surest path and turns unknowns into ranked questions

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/projection/inventory_graph.go`, `internal/projection/inventory_graph_query.go`, `internal/projection/inventory_graph_questions.go`, `internal/projection/inventory_graph_text.go`, `internal/projection/inventory_graph_*_test.go`, ADR-0008, ADR-0034

## Context

`compound system graph`, `compound system depends` and `compound system impact` read the stored inventory snapshot as a graph. Their code and tests carried the reasons for how a walk goes, how sure an answer is, and which questions a person is asked, as comments. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### What the graph is

From `internal/projection/inventory_graph.go:3-14`:

> The system graph: the stored inventory snapshot read as nodes and typed
> links, and three questions any agent can ask of it: what does X depend on,
> what depends on X, and what is not known.
>
> Relations are data (the kinds file says what each one means). A walk for
> "depends" follows depends relations and parent (plus route relations when
> it starts from a hostname); "impact" follows the same links backwards, and
> route links too. A path is only as sure as its weakest link: an inferred
> link is never shown as observed. Product references resolve through
> Compound's product identity owner, which the caller passes in; an
> unresolved one stays in the graph as an unknown product. The graph reads
> only files under COMPOUND_HOME and makes no external call.

### Relations are data

From `internal/projection/inventory_kinds.go:32-35`:

> Relation meanings. A depends relation means the source cannot work without
> the target; the graph walks depends relations (and parent) for "what does X
> depend on", route relations when it starts from a hostname, and identity
> relations for the sign-ins and secret stores a thing rests on.

From `internal/projection/inventory_kinds.go:45-46`:

> InventoryRelParent is the link name of a resource's parent. It is not a
> relation row: parent counts as runs_on.

From `internal/projection/inventory_kinds.go:150-151`:

> Relation returns the served relation with the given id. parent is served
> as runs_on.

From `internal/projection/inventory_kinds.go:286-287`:

> ValidateInventoryRelations checks unique token-shaped relation ids, titles
> both ways and a known meaning. parent is reserved: it is served as runs_on.

### Nodes, ownership and product references

From `internal/projection/inventory_graph.go:57-59`:

> InventoryProductResolver maps a product reference ("product:<id>" as a
> collector wrote it) to the canonical "product:<id>" of Compound's product
> identity owner, or false when no product matches. nil resolves nothing.

From `internal/projection/inventory_graph.go:70-72`:

> ObservedAt is when a source last really saw it (v0.2, optional): the
> oldest any of its resources gives, since a scout file carries older
> evidence than the snapshot.

From `internal/projection/inventory_graph.go:77-80`:

> inventoryRelOwnedBy is the ownership relation: a domain, service or host
> owned by an account. Its meaning is other, so a depends walk leaves it to
> "rests on"; an impact walk follows it backwards, since what an account owns
> stops when the account goes.

From `internal/projection/inventory_graph.go:106-108`:

> buildInventoryGraph reads an observation as nodes and links. Product
> resources merge into one node per canonical product; a parent is a runs_on
> link; the same link twice keeps its strongest confidence.

From `internal/projection/inventory_graph.go:169-170`:

> A parent is what a thing runs on, except an account: a domain or a
> site whose parent is an account is owned by it, it does not run on it.

From `internal/projection/inventory_graph_depends_text_test.go:86-87`:

> A parent that is an account is ownership, not a place a thing runs on; and
> what an account owns depends on it: impact walks ownership backwards.

From `internal/projection/inventory_graph_questions_test.go:117-118`:

> The account owns the host and the domain: what it owns stops when it goes,
> so it is the most shared piece, then the host.

From `internal/projection/inventory_graph_test.go:298-299`:

> Without the identity owner nothing resolves: every product is unknown,
> kept, and shown as such.

From `internal/projection/inventory_view.go:41-42`:

> Products resolves product references (the CLI passes Compound's product
> identity owner); nil leaves every product reference unknown.

### Walks follow the surest path

From `internal/projection/inventory_graph.go:271-275`:

> walk is a bounded breadth-first walk from starts (node -> confidence rank)
> over the links follow accepts (backwards when reverse). It runs once per
> confidence level, surest first, so each node gets the confidence of its
> surest path: the weakest link on that path. Every node is counted once and
> a cycle ends because a reached node is never entered again.

From `internal/projection/inventory_graph.go:346-350`:

> codeAndAddresses looks around the things a depends walk reached: where the
> code is (code_in links), which hostnames serve them (serves links, and
> route links from a hostname into them) with the first thing each address
> leads to, and the domain each address belongs to. Each is reached once, by
> its surest and then shortest link; a path is as sure as its weakest link.

From `internal/projection/inventory_graph.go:422-424`:

> Via is the thing this step was reached from; Rel is the link between
> them, read from the dependent side ("depends on" for depends, "is
> depended on" for impact).

From `internal/projection/inventory_graph.go:441-442`:

> viaIsTarget: the link runs from this step to Via (an address reached
> by its route into the walk, or any impact step), not from Via to it.

From `internal/projection/inventory_graph_query.go:189-192`:

> Code is where its code is (code_in links from the start and from what
> the walk reached). Addresses are the hostnames that serve it (serves
> links, and route links from a hostname into what the walk reached), each
> followed by the first thing its route leads to. Both are depends only.

From `internal/projection/inventory_graph_query.go:290-293`:

> BuildInventoryDepends answers "what does X depend on": everything X cannot
> work without, walking depends relations and parent (and route relations
> when X is a hostname) up to q.Depth links; then the accounts, identities
> and secret stores those rest on; then where the walk stopped at not known.

From `internal/projection/inventory_graph_query.go:321-323`:

> Where its code is and which addresses serve it. Both, and the domain each
> address belongs to, also seed what it rests on: a domain or a service an
> address leads to is owned by an account.

From `internal/projection/inventory_graph_query.go:392-394`:

> BuildInventoryImpact answers "what depends on X": everything that cannot
> work without X, through any number of depends, parent or route links, each
> counted once, products first, then by kind.

From `internal/projection/inventory_graph_test.go:100`:

> code_in is not a dependency: the repo is not in the walk.

From `internal/projection/inventory_graph_test.go:173-174`:

> The surest path wins when there are several: the full fixture reaches
> the web container also through observed links.

From `internal/projection/inventory_graph_test.go:248`:

> From anything else a route link is not a dependency.

### What a thing rests on

From `internal/projection/inventory_graph.go:53-54`:

> inventoryAccessKinds are the kinds a thing "rests on": the account, the
> sign-in identity and the store that keeps its secret.

From `internal/projection/inventory_graph.go:437-438`:

> StoreKind is a secret store's kind (vault, keychain, key_file, ...),
> never what it holds.

From `internal/projection/inventory_graph_query.go:345-346`:

> What it rests on: identity links, and any link to an account, identity
> or secret store, from everything reached, as far as they go.

From `internal/projection/inventory_graph_test.go:114-115`:

> The account owns the host (declared) and the domain of the address that
> serves the shop (observed): it rests on the surer one.

### Finding the start

From `internal/projection/inventory_graph_query.go:213-216`:

> find resolves a query to one node: an exact id or a resource id merged into
> a node; otherwise the union of a product the identity owner resolves, a
> case-insensitive label, and a masked id tail ("…ab12"). Several matches are
> ambiguous.

From `internal/projection/inventory_graph_test.go:329`:

> Two masked ids that look alike are no help: the text says to use the full id.

From `internal/projection/inventory_graph_test.go:334`:

> The masked id the text shows is enough to ask again.

### Answer order and bounded output

From `internal/projection/inventory_graph.go:517-518`:

> less orders steps: products first when asked, then by depth when asked,
> then by kind (in kinds-file order), label and id.

From `internal/projection/inventory_graph_query.go:73`:

> maxInventoryEdgeList bounds the JSON link list; the total is always given.

### A missing snapshot is a state, not an error

From `internal/projection/inventory_graph_query.go:76-78`:

> BuildInventoryGraph projects the stored snapshot as a graph. It fails only
> on an invalid embedded kinds file or an unknown --kind or --rel; a missing
> snapshot is a "missing" state with a notice.

### Where an answer stops at not known, and the questions it raises

From `internal/projection/inventory_graph_coverage_test.go:27-28`:

> A fact no reader reports for any thing of a kind is a gap in what is
> collected: one line with the count, not one question per thing.

From `internal/projection/inventory_graph_coverage_test.go:62-63`:

> Once one datastore reports it, the fact is collected: the others become
> questions and the gap is gone.

From `internal/projection/inventory_graph_coverage_test.go:78-80`:

> Questions are ranked by how many products depend on what they are about,
> then by dependents, then by label; the default text shows the top 12 with
> the total and how to see them all.

From `internal/projection/inventory_graph_coverage_test.go:130-131`:

> An identity's second-factor and recovery questions are asked only when an
> account signs in with it.

From `internal/projection/inventory_graph_query.go:361-362`:

> Where it stops at not known: unknown things, facts whose value is
> not_known, and things at the depth limit that have more below them.

From `internal/projection/inventory_graph_questions.go:3-5`:

> What the graph adds to `compound system inventory`: the pieces many things
> depend on, the questions a person can settle with one declared line, and
> one attention row for product references Compound does not know.

From `internal/projection/inventory_graph_questions.go:38-41`:

> InventoryQuestion is one thing not known that a declared line settles. Kind
> is "<resource kind>.<fact>"; About is the resource id. Products and
> Dependents are how many products and things depend on it (the impact
> walk): questions are ranked by them, so the ones that matter come first.

From `internal/projection/inventory_graph_questions.go:53-57`:

> InventoryCoverageGap is a fact that no reader reports for any thing of a
> kind. That is a gap in what is collected, not a question for a person
> about each thing, so it is shown once. Kind is "<resource kind>.<fact>";
> Resources counts the things that would each have been asked; About lists
> their ids.

From `internal/projection/inventory_graph_questions.go:114-115`:

> shared lists the pieces with at least two dependents, most products first,
> then most dependents; at most inventorySharedMax.

From `internal/projection/inventory_graph_questions.go:168-173`:

> questions are generated from facts that are not known (or no) where one
> declared line would settle them, ranked by how many products and things
> depend on what they are about. A fact that no thing of its kind reports is
> a gap in what is collected: it becomes one coverage gap, not a question per
> thing. A sign-in identity's second-factor and recovery questions are asked
> only when an account signs in with it.

From `internal/projection/inventory_graph_questions.go:189`:

> deployment -> most deployments any of its products has

From `internal/projection/inventory_graph_questions.go:242`:

> no account signs in with it: its factors are not a question

From `internal/projection/inventory_graph_questions_test.go:78`:

> One deployment only: live not known is not a question.

From `internal/projection/inventory_graph_questions_test.go:102-103`:

> A fact on file as no keeps the identity and backup questions, and a
> datastore that says no is a warning, not a question.

From `internal/projection/inventory_view.go:59-65`:

> Shared lists the pieces several things depend on (top 15, products
> first); Questions lists what is not known and the declared line that
> settles it. Both come from the graph over the whole snapshot, narrowed by
> the kind and provider filter. Questions are ranked by how many products
> and things depend on what they are about. CoverageGaps are facts no
> reader reports for any thing of a kind: one line each, not one question
> per thing.

### The graph text view folds long groups

From `internal/projection/inventory_graph_depends_text_test.go:134-136`:

> Long groups fold to a few rows with a count and the option that lists
> them; what lies beneath a machine folds into the machine's line; --all
> unfolds everything. The answer says when its information was last seen.

From `internal/projection/inventory_graph_text.go:142-143`:

> inventoryStepTags are the parts of a step a person must not miss: a link or
> path that is less than observed, warnings, a carried or unknown thing.

From `internal/projection/inventory_graph_text.go:164-165`:

> inventoryTextFold is how many rows a folded group of a depends or impact
> answer shows before "... and N more"; --all unfolds every group.

From `internal/projection/inventory_graph_text.go:171-172`:

> inventoryMachineKinds are the kinds whose own needs a depends answer folds:
> a host or a guest also serves many things besides the one asked about.

From `internal/projection/inventory_graph_text.go:258-260`:

> how reads a step from the thing that reached it: "<rel> <name>" when the
> start reached it, "<name> · <via> <rel> it" deeper. Tags mark a link or path
> that is not observed, warnings, and a carried thing.

From `internal/projection/inventory_graph_text.go:302-303`:

> What lies beneath a machine is folded into the machine's line: the
> machine it runs on is named, the rest counted (--all lists them).

From `internal/projection/inventory_graph_text.go:452-454`:

> restsOn renders accounts, sign-in identities and where their secrets are
> kept as a tree: each root says what it came from, each child how it hangs
> on its parent.

From `internal/projection/inventory_graph_text.go:530-531`:

> seen says when the information was last seen: the snapshot, second-hand
> evidence older than it, and things carried from a source's last good read.

### Ids are masked in every text answer

From `internal/projection/inventory_graph_test.go:408-409`:

> No full id of any thing appears in any text output, the inventory view
> and its questions included.

### How the graph tests are built

From `internal/projection/inventory_graph_depends_text_test.go:32-34`:

> A depends answer says where the code is and which addresses serve the
> thing, and what it rests on includes the accounts that own those
> addresses and what they lead to, with each account's sign-in and store.

From `internal/projection/inventory_graph_depends_text_test.go:92`:

> the DNS reader gives the account as the domain's parent

From `internal/projection/inventory_graph_depends_text_test.go:144`:

> after the appends: a pointer into the grown slice

From `internal/projection/inventory_graph_fixture_test.go:3-8`:

> A synthetic v0.2 observation shaped like a small real estate of systems:
> two products (one spelled two ways), a deployment on a container on a guest
> on a host, a shared database, a hostname, a domain, an account with its
> sign-in identity, secret store and recovery mailbox, a repository, a backup
> target, an outside service, a cycle and one unknown product reference.
> Every name is made up; hosts use .example.

From `internal/projection/inventory_graph_fixture_test.go:116-117`:

> gfResolver stands in for Compound's product identity owner (the CLI passes
> the real one): it knows two products, the second under two spellings.

From `internal/projection/inventory_graph_questions_test.go:30-32`:

> reportedElsewhere adds a second identity (an account signs in with it) and
> a second datastore that report recovery_on_file and backed_up, so those
> facts are collected for their kinds and stay questions, not coverage gaps.

From `internal/projection/inventory_graph_questions_test.go:45`:

> A second deployment for the shop product, so whether each is live matters.

From `internal/projection/inventory_graph_questions_test.go:141`:

> Without the identity owner, every product reference is unknown: still one row.

From `internal/projection/inventory_graph_test.go:3-8`:

> Falsifiers for the system graph and its walks. Each fails without the
> feature it names: confidence never rises along a path, a cycle ends, the
> depth limit holds, impact counts each dependent once, product references
> resolve through the identity owner (both spellings) or show as unknown,
> carried things keep their links, ambiguity is refused, and text output
> masks every id. All data is synthetic.

From `internal/projection/inventory_graph_test.go:145-146`:

> Without the second container's links, the guest and the host are
> reached only through the inferred deployed_on link.

From `internal/projection/inventory_graph_test.go:270-271`:

> The cycle between the containers does not count anything twice, and a
> hostname that routes to a container is hit when the host goes.

## Consequences

The code carries no comment that points here; this record points at the code. A change to the walks, the questions or the text view updates the section it changes. No excuse comments were found in this part of the slice.
