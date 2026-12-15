# ADR-0056: `where` folds one product's spellings into one named group, answers unknown honestly, and binds work to an app only when every key agrees

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/where.go`, `internal/product/where_test.go`, `internal/product/authority.go`, `internal/product/results_due.go`, `internal/product/product.go`, ADR-0008

## Context

`compound product where` answers where a product runs and how it gets there, and the same identity owner names each app once for growth, results, the inventory and work binding. One product is often several ledger entities. The code and tests carried, as comments, the reasons for how spellings fold, how a path selects a target, when two records conflict, and when a piece of work is bound to an app. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### One product is one group under one name

From `internal/product/authority.go:35-36`:

> Aliases are the other spellings of the same product whose records are
> counted in this row; ProductID is the identity owner's one name.

From `internal/product/authority.go:188-190`:

> foldAuthorityProducts groups the product ids that records name by the
> identity owner, so one app is one row under its one name however many
> spellings its records use. An id the owner does not know stays its own row.

From `internal/product/product.go:95-97`:

> Aliases are other names this product is known by (a former slug, a brand
> rename). They are registered on the ledger entity so Where can join a
> renamed product's records; they never mint an entity of their own.

From `internal/product/results_due.go:16`:

> ProductID is the identity owner's one name for the app.

From `internal/product/where.go:47-50`:

> GroupID is the one name the product goes by everywhere: app pages,
> results, the inventory, the dependency graph, and the app a piece of
> work records. ProductID stays the deploy target the answer selected;
> a product with an app and a web side has one GroupID and two targets.

From `internal/product/where.go:112`:

> WhereAll reports every product once, however many entities spell it.

From `internal/product/where.go:131-132`:

> signalRows counts product signal rows per lowercased product id; the
> main spelling of a group is the registered member signals name most.

From `internal/product/where.go:146-147`:

> registeredEntity reports whether a product entity was registered with
> identity facts, as opposed to a slug some writer only put a claim on.

From `internal/product/where.go:152-158`:

> mainSpelling is the one rule that picks the name a product group goes by.
> Among registered spellings, the one the product signal ledger names most
> wins; ties go to the first in sort order. A group with no registered
> spelling chooses among all of them the same way. Signal writers are the
> longest-running writers of product ids, so this is the spelling the app
> pages and results already show; a separator-variant registered later does
> not take the name over. ids must be sorted.

From `internal/product/where.go:175-176`:

> signalSpellingRows counts the signal rows that name each product spelling,
> with the same filter the growth projection applies to its signal rows.

From `internal/product/where.go:245-246`:

> Some writers record claims on a product id without registering it. They
> are still spellings of a product, so they join by slug alone.

From `internal/product/where.go:266-267`:

> identityKey folds a product reference to what every writer agrees on: the
> slug's letters and digits. product:a-b, product:a_b, and "A B" share a key.

From `internal/product/where.go:279-280`:

> appIdentity returns a store identity that belongs to exactly one app: its
> bundle id or its App Store id, in whichever surface form a writer used.

From `internal/product/where.go:357-358`:

> A declared alias joins only when it spells another product's slug; an
> alias that names no product ("feed API for X") joins nothing.

From `internal/product/where.go:694-695`:

> legacy collects frozen bare-slug authority rows whose slug folds to one of
> the group's slugs or declared aliases.

### Where answers known, unknown or unresolved, and never invents a place

From `internal/product/where.go:15-16`:

> Where statuses. Known and unknown are both successful answers; only an
> unresolved query means the reader could not find the product at all.

From `internal/product/where.go:18`:

> the query selects exactly one recorded place

From `internal/product/where.go:19`:

> the product has several deploy targets (app, web, API); name one

From `internal/product/where.go:20`:

> the product exists; nothing records where it runs

From `internal/product/where.go:21`:

> two records of the same target disagree on its place

From `internal/product/where.go:22`:

> the query names more than one product

From `internal/product/where.go:23`:

> the query names no product

From `internal/product/where.go:26-28`:

> legacyDeploymentPredicates are the runtime facts internal/authority wrote on
> bare-slug entities before deployment moved onto product entities. They are
> shown beside the answer, never promoted into it: that registry is frozen.

From `internal/product/where.go:31-33`:

> WhereTarget is one recorded deployment: the product entity that carries it
> and where that surface runs. An app and its web/API side are separate
> targets of one product, each with its own place and command.

From `internal/product/where.go:40-42`:

> WhereReport answers "where does this product run, and how does it get there".
> Deployment is filled only when the query selects exactly one target; every
> recorded target is listed in Targets either way.

From `internal/product/where.go:56-57`:

> Legacy holds the frozen bare-slug authority rows for the same product,
> keyed by predicate. Context for a human, not a deploy instruction.

From `internal/product/where.go:64-75`:

> Where resolves query — a product id, slug, display name, alias, stable
> identifier, or a path inside a product checkout — to one product and reports
> its recorded deployment.
>
> One product is often several ledger entities: writers disagree on separators
> (product:a-b vs product:a_b), a rename leaves the old slug behind, and an app
> and its registry page are imported separately. Where folds those together
> before answering, so a fact recorded under one spelling answers a question
> asked under another. It folds only on evidence of identity — the same slug
> once separators are ignored, a shared App Store bundle or app id, or an
> alias the product itself declares — never on a shared URL, because one
> service can front several products.

From `internal/product/where_test.go:103-105`:

> TestWhereUnknownNeverInventsACommand pins the answer for a product with no
> contract: status unknown, an empty deployment, and a next step that sends the
> agent to ask. An agent will run whatever command this reader prints.

From `internal/product/where_test.go:126-128`:

> TestWhereReportsConflictWithoutPicking: two records of the same target claim
> different places. Choosing one would aim a deploy at a machine the other
> record says is wrong, so the reader names both and resolves neither.

From `internal/product/where_test.go:130-131`:

> Both records come from one checkout — a slug renamed in place — so they
> describe the same target and cannot both be right.

From `internal/product/where_test.go:203-205`:

> TestRunWhereCLIJSONIsTheReport keeps the agent-facing JSON identical to the
> report the tests above pin, and makes an unresolved query a non-zero exit so
> a script cannot mistake "no such product" for "no deployment".

### Identity folds on slug, app identity and declared alias, never on a shared URL

From `internal/product/where_test.go:14-17`:

> registryBundle is the shape the product-registry writer imports: surfaces and
> channels, no deployment. Its ids keep hyphens (product:tide-log), while the
> contract importer's normalizer produces underscores (product:tide_log) —
> the split that left one product as several ledger entities.

From `internal/product/where_test.go:55-59`:

> TestWhereJoinsSpellingVariantsOfOneProduct is the depth test for the reader:
> the deployment lives on the contract entity, the query names the registry
> spelling, and the answer must still be the contract's place and command. A
> reader that only looks up the exact entity id answers "unknown" here — which is
> what every agent got before, while the fact sat one underscore away.

From `internal/product/where_test.go:86-88`:

> TestWhereFollowsContractAliases covers a rename the spelling fold cannot see:
> the contract's slug is `inkwell` and it lists Quillmark as an alias, while
> the registry still holds product:quillmark. Only the declared alias joins them.

From `internal/product/where_test.go:179-180`:

> TestWhereAllCoversEveryProductOnce is the portfolio view: each product appears
> exactly once however many spellings it has, with its place or unknown.

From `internal/product/where_test.go:225-228`:

> TestWhereFoldsOnAppIdentityNotSharedURLs pins what counts as identity. An iOS
> app and its store page share a bundle id and are one product. A feed service
> that serves that product's API shares its URLs and is not — folding on URLs
> would hand the app's deploy command to the service, or the reverse.

From `internal/product/where_test.go:368-375`:

> TestOneNamePerAppAcrossOwnerGrowthAndResults pins the one rule for an
> app's name. A product registered under two spellings, where only one
> spelling carries the deploy target, used to be named by the deploy target
> in `where` (and so in the inventory and the graph), by the spelling signals
> use on the app pages, and by both spellings in the results list. Now the
> owner names the group once: `where` keeps the deploy target as product_id
> and adds group_id, growth names the app by that group_id, and the results
> list folds both spellings into one row under it.

### A path resolves by the longest recorded checkout, and a workspace root is not selected

From `internal/product/where.go:398-403`:

> match returns the groups the query names, using the strongest tier any
> entity matches at: exact id, then folded slug, then stable identifier, then
> alias, then the longest recorded checkout path containing the query path.
> Only an exact id or a path inside a target's own checkout also selects that
> entity's target; a name names the product, and a product with several
> targets stays open until one is chosen.

From `internal/product/where.go:469-471`:

> A checkout that holds another target's checkout is a workspace:
> the path names the product, not this target. Selecting the root
> here would hand a sibling app's directory the root's command.

From `internal/product/where.go:485-487`:

> containsOtherTarget reports whether entity i's checkout path is a strict
> ancestor of the checkout of another member of its product that records a
> deployment.

From `internal/product/where_test.go:164-165`:

> TestWhereResolvesByRepoPath lets an agent ask from inside a checkout: a path
> under a product's recorded source path resolves to that product.

From `internal/product/where_test.go:260-263`:

> TestWhereResolvesFromInsideAnImportedCheckout runs the real path an agent
> takes: a contract is imported from its checkout, then the agent asks from a
> subdirectory. The contract names a repo URL and an authority-host path on
> another machine, so only the contract's own directory can answer.

From `internal/product/where_test.go:317-321`:

> TestWherePathInsideAWorkspaceDoesNotSelectItsRootTarget: the web contract
> sits at the product root and the app contract in a subdirectory. A path in a
> third sibling (an Android app, a docs folder) is inside the root checkout, but
> handing it the root's deploy command would run the web deploy for an
> unrelated surface. The path must name the product and leave the choice open.

### Targets are split by source; same source and different place is a conflict

From `internal/product/where.go:586-590`:

> targets collects each member's recorded deployment. Two members whose
> records come from the same source — the same checkout or repository, as
> when a contract's slug is renamed in place — describe one target: if they
> agree the newer stands, and if they disagree on the place that is a
> conflict. Members from different sources are different targets.

From `internal/product/where.go:620-622`:

> A checkout path pins the exact contract directory; a repository ref
> is shared by every contract in that repository. Use repository refs
> only when a record carries no checkout path.

From `internal/product/where.go:675-677`:

> sourceIdentity reduces a checkout path or repository reference to a form two
> writers agree on, so the same source is recognised however it was spelled.
> Anything else (URLs, bundle ids) is not a source and yields "".

From `internal/product/where_test.go:280-284`:

> TestWhereListsSeparateTargetsWithoutCallingThemAConflict: an app repo and a
> web/API repo of one product record different places because they run in
> different places. Asking for the product lists both; asking for one target
> (by its id or from inside its checkout) selects it. Calling this a conflict
> would send an agent to "reconcile" two contracts that are both right.

From `internal/product/where_test.go:345-348`:

> TestWhereContractsSharingARepositoryAreSeparateTargets: an app contract at a
> repository's root and a landing contract in its subfolder share one remote.
> Their checkouts differ, so they are two targets — not one target whose two
> records disagree.

### Work is bound to an app only when every recorded key agrees

From `internal/product/where.go:134-136`:

> systems are the registered system: slugs, and systemPaths the recorded
> folders of entities whose parent is a system. They are the second kind
> of home a piece of work can have; `where` itself still answers products.

From `internal/product/where.go:725`:

> App binding statuses: the answer to "which app is this work for".

From `internal/product/where.go:727`:

> exactly one app matches by a recorded key

From `internal/product/where.go:728`:

> no recorded key names an app

From `internal/product/where.go:729`:

> recorded keys name more than one app; nothing is set

From `internal/product/where.go:732-733`:

> App binding keys, in the order they are consulted. Each is a value the work
> itself records; none is a guess from a name.

From `internal/product/where.go:735`:

> canonical surface is product:<id>[:...]

From `internal/product/where.go:736`:

> canonical surface is a folder

From `internal/product/where.go:737`:

> the git worktree the work runs in

From `internal/product/where.go:738`:

> the folder its context pack was built for

From `internal/product/where.go:751-753`:

> AppBinding is the owner's answer for one piece of work. ProductID is the
> app's group id, set only when Status is bound; Key names the recorded key
> that decided it. Reason says why in plain words, also when nothing is set.

From `internal/product/where.go:757-758`:

> SystemID is set instead of ProductID when the one home that matches is
> a system (a registered system: entity) rather than an app.

From `internal/product/where.go:765-766`:

> AppResolver answers AppBinding questions against one read of the identity
> owner, so a caller binding many items reads the ledger once.

From `internal/product/where.go:787-792`:

> Resolve sets an app only when every recorded key that names an app names
> the same one. A key that names two apps, or two keys that name different
> apps, leave it empty: a wrong label is worse than none. A product reference
> must resolve through the owner (slug, separator fold, identifier or declared
> alias); a folder must lie inside a checkout a product records, by longest
> path. A folder whose name merely looks like an app names nothing.

From `internal/product/where.go:847-848`:

> productSurfaceRef returns the product reference a canonical surface names:
> product:<id>, optionally followed by :<detail>. Anything else names none.

From `internal/product/where.go:882-884`:

> pathGroupIDs names the homes whose recorded folder holds path, by the
> longest recorded folder: a product group, or a system whose member entity
> records the folder. Two homes at that same depth both answer.

From `internal/product/where_test.go:440-444`:

> TestResolveAppSetsOneAppOrNone pins the rule work binding relies on: an app
> is set only when every recorded key that names an app names the same one,
> it is the app's one group id, and the key that decided it is reported. Two
> candidate apps, a folder that only looks like an app, or a bare name set
> nothing.

From `internal/product/where_test.go:492-496`:

> TestResolveAppGivesASystemAHome: work in a system's own code (not an app)
> used to resolve to nothing, because the lookup only read products. An
> entity whose parent is a system now makes that system a second kind of
> home. An app checkout nested inside the system's folder still wins by the
> longer path, and a folder no entity links to a system stays unresolved.

### The where verb lives in the product package

From `internal/product/where.go:932-938`:

> RunWhereCLI is `compound product where`. It lives here rather than in
> cmd/compound, which sits on its file-count ratchet; cmd/compound only
> dispatches. An unresolved or ambiguous query exits 1 so a script cannot
> mistake "no such product" for "no deployment recorded".
>
> compound product where <product|path> [--json]
> compound product where --all [--json]

## Consequences

The code carries no comment that points here; this record points at the code. A change to identity folding, target selection, conflict rules or app binding updates the section it changes. No excuse comments were found in this part of the slice.
