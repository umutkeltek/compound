// Shell cases: the frame every page sits in (sidebar, section tabs,
// breadcrumb, page header). Each case fails on the earlier shell.
//
//  1. The menu is six sections named after what the operator asks, in order,
//     and every page address on disk belongs to one section and one tab.
//  2. The sidebar shows only the sections and one count (what waits for him,
//     on Today): no Work count, no page counts, no "+" that adds nothing, and
//     the app he is on stays visible.
//  3. Pages that pass an earlier name to PageHeader still get their page, and
//     the page header ends with its section's pages as tabs.
//  4. The breadcrumb says section, then page, then item, and an unknown
//     address says it is not found.
//  5. Search finds pages by name, earlier name and purpose; apps by name and
//     alias; waiting decisions by the words Today shows; open work by title.
//     Each result says its kind and links through lib/links.ts; a read still
//     loading says so; Enter opens, arrows move, Escape closes (Radix dialog).
//  6. A wrong address gets a console page with a way back to the right list
//     (root, an unknown app, an unknown work item); a failed page offers
//     "Try again"; the shared loading frame mirrors no single page.
//  7. Nothing floats over the content: the Ask button and its free-text box
//     are gone, and their canned views are named quick views in search.
//  8. The browser connection left the top bar for Settings and says it is
//     not used for anything yet, in the one shared sentence.
//  9. A header button leads somewhere he is not already looking: no scroll to
//     what is on screen, no repeat of a tab; anchors land below the top bar.
// 10. The build note says in plain words what it means and who handles it,
//     leads to no page that says nothing about it, and can be dismissed until
//     the source moves again.
// 11. Small things that misled: the workspace block is not a fake switcher;
//     the app dot has a legend; the status card is plain and links to its
//     Settings section; auto-refresh off is honoured by every timer and
//     remembered; depth chosen on Today hides nothing elsewhere; each browser
//     tab has its own title; an item page does not borrow its list's purpose.
//
// Run: bun scripts/shell-cases.mjs
import assert from "node:assert/strict";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative, sep } from "node:path";
import { fileURLToPath } from "node:url";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { AppRouterContext } from "next/dist/shared/lib/app-router-context.shared-runtime.js";
import { PathnameContext, SearchParamsContext } from "next/dist/shared/lib/hooks-client-context.shared-runtime.js";

const experience = await import("../src/lib/experience.ts");
const { NAV_SECTIONS, placeForPath, placeForName, sectionTabs } = experience;
const { Nav } = await import("../src/components/Nav.tsx");
const { NavAppLinks, visibleApps } = await import("../src/components/NavAppLinks.tsx");
const { PageHeader } = await import("../src/components/kit/PageHeader.tsx");
const { breadcrumbFor } = await import("../src/components/kit/Breadcrumb.tsx");
const { searchResults } = await import("../src/components/CommandK.tsx");
const { buildSearchIndex } = await import("../src/app/api/search/build.ts");

const router = Object.fromEntries(["push", "replace", "refresh", "back", "forward", "prefetch"].map((k) => [k, () => {}]));
const render = (path, element) =>
  renderToStaticMarkup(
    createElement(AppRouterContext.Provider, { value: router },
      createElement(PathnameContext.Provider, { value: path },
        createElement(SearchParamsContext.Provider, { value: new URLSearchParams() }, element))));
const count = (html, needle) => html.split(needle).length - 1;
// Short failure messages: never dump a whole page into the log.
const has = (html, re, msg) => assert.ok(re.test(html), msg ?? `expected ${re}`);
const hasNot = (html, re, msg) => assert.ok(!re.test(html), msg ?? `unexpected ${re}`);

// ---------- 1. six sections, in his words, and every address placed ----------
assert.deepEqual(
  NAV_SECTIONS.map((s) => s.label),
  ["Today", "Apps", "Work", "Agents", "Knowledge", "Settings"],
  "the menu is six sections in this order",
);
for (const section of NAV_SECTIONS) {
  assert.match(section.question, /\?$/, `${section.label} names the question it answers`);
  for (const page of section.pages) {
    assert.ok(page.description.trim().length > 10, `${page.label} has a plain purpose line`);
  }
}

const expected = {
  "/": ["today", "Today"],
  "/reviews": ["today", "All decisions"],
  "/apps": ["apps", "All apps"],
  "/apps/sample-app": ["apps", "All apps"],
  "/apps/funnel": ["apps", "Funnel"],
  "/growth": ["apps", "Growth gaps"],
  "/loops": ["apps", "Results"],
  "/ads": ["apps", "Ads"],
  "/work": ["work", "Work"],
  "/work/work_sample": ["work", "Work"],
  "/flow": ["work", "Work"],
  "/projects": ["work", "Projects"],
  "/live": ["agents", "Working now"],
  "/executors": ["agents", "All agents"],
  "/traffic": ["agents", "Waiting on each other"],
  "/memory": ["knowledge", "Memory"],
  "/map/memory": ["knowledge", "Memory"],
  "/standing-law": ["knowledge", "Rules"],
  "/sources": ["knowledge", "Sources"],
  "/settings": ["settings", "Settings"],
  "/routing": ["settings", "Models and cost"],
  "/map": ["settings", "Skills and tools"],
  "/map/lineage": ["settings", "Evidence history"],
  "/map/lineage/rec_sample": ["settings", "Evidence history"],
  "/representation": ["settings", "View library"],
};
for (const [path, [section, label]] of Object.entries(expected)) {
  const place = placeForPath(path);
  assert.ok(place, `${path} belongs to a section`);
  assert.equal(place.section.id, section, `${path} section`);
  assert.equal(place.page.label, label, `${path} page`);
}
assert.equal(placeForPath("/nonsense"), null, "an address the console does not have is not given a page name");

// Every page.tsx on disk is placed: a new page cannot ship outside the menu.
const appDir = fileURLToPath(new URL("../src/app/", import.meta.url));
function pageRoutes(dir) {
  const out = [];
  for (const entry of readdirSync(dir)) {
    const full = join(dir, entry);
    if (statSync(full).isDirectory()) {
      if (entry === "api") continue;
      out.push(...pageRoutes(full));
    } else if (entry === "page.tsx") {
      const rel = relative(appDir, dir).split(sep).filter(Boolean).filter((seg) => !/^\(.*\)$/.test(seg));
      out.push("/" + rel.map((seg) => (seg.startsWith("[") ? "sample_segment" : seg)).join("/"));
    }
  }
  return out;
}
const routes = pageRoutes(appDir);
assert.ok(routes.length >= 20, "found the console's pages");
for (const route of routes) {
  assert.ok(placeForPath(route), `${route} has a section and a tab in lib/experience.ts`);
}

// The route table, as the report prints it.
const table = Object.keys(expected).map((path) => {
  const place = placeForPath(path);
  return `${path} -> ${place.section.label} / ${place.page.label}`;
});
assert.equal(table.length, Object.keys(expected).length);

// Tabs: one row per multi-page section; Work has one page and no row; the
// Settings back room holds the pages agents use; Projects left the menu.
assert.deepEqual(sectionTabs(NAV_SECTIONS[0]).main.map((p) => p.label), ["Today", "All decisions"]);
assert.deepEqual(sectionTabs(NAV_SECTIONS[1]).main.map((p) => p.label), ["All apps", "Funnel", "Growth gaps", "Results", "Ads"]);
assert.deepEqual(sectionTabs(NAV_SECTIONS[2]).main, [], "a one-page section shows no tab row");
assert.deepEqual(sectionTabs(NAV_SECTIONS[3]).main.map((p) => p.label), ["Working now", "All agents", "Waiting on each other"]);
assert.deepEqual(sectionTabs(NAV_SECTIONS[4]).main.map((p) => p.label), ["Memory", "Rules", "Sources"]);
assert.deepEqual(sectionTabs(NAV_SECTIONS[5]).main.map((p) => p.label), ["Settings", "Models and cost"]);
assert.deepEqual(sectionTabs(NAV_SECTIONS[5]).backRoom.map((p) => p.label), ["Skills and tools", "Evidence history", "View library"]);

// ---------- 2. the sidebar ----------
const apps = Array.from({ length: 9 }, (_, i) => ({
  slug: `sample-app-${i}`, name: `Sample App ${i}`, hue: "#777777", stale: false, noData: false, kind: "app",
}));
const sidebar = render(
  "/apps/sample-app-8",
  createElement(Nav, {
    decideCount: 7,
    workCount: 3,
    apps: createElement(NavAppLinks, { apps, total: apps.length }),
  }),
);
assert.equal(count(sidebar, "data-nav-section="), 6, "the sidebar lists the six sections");
assert.deepEqual(
  [...sidebar.matchAll(/data-nav-section="([a-z]+)"/g)].map((m) => m[1]),
  ["today", "apps", "work", "agents", "knowledge", "settings"],
);
assert.equal(count(sidebar, "data-nav-count="), 1, "one count in the sidebar");
has(sidebar, /data-nav-count="waiting"[^>]*>7</, "the count is what waits for him");
has(sidebar, /7 decisions wait for you/, "the count says what it counts, in the pages' words");
hasNot(sidebar, /decision group/, "the tooltip uses the pages' word");
hasNot(sidebar, />3</, "no Work count");
hasNot(sidebar, /Essentials|>System<|>Growth</, "no machine-part group names");
hasNot(sidebar, /href="\/growth"/, "no '+' that opens Growth; Growth is a tab under Apps");
has(sidebar, /data-active="true"[^>]*data-nav-section="apps"/, "the Apps section is active on an app page");
has(sidebar, /<a [^>]*aria-current="page"[^>]*href="\/apps\/sample-app-8"/, "the app he is on is shown, though it ranks ninth");
assert.equal(visibleApps(apps, "sample-app-8", false).length, 7, "six plus the current app");
assert.equal(visibleApps(apps, "sample-app-2", false).length, 6);
has(sidebar, /Show 2 more/, "the hidden count leaves out the app already shown");

// ---------- 3. PageHeader: earlier names keep working, tabs under the header ----------
for (const [old, label] of [
  ["Decide", "All decisions"], ["Portfolio", "All apps"], ["Growth", "Growth gaps"], ["Live", "Working now"],
  ["Agents", "All agents"], ["Coordination", "Waiting on each other"], ["Routing", "Models and cost"],
  ["Map", "Skills and tools"], ["Views", "View library"], ["Today", "Today"], ["Work", "Work"],
  ["Projects", "Projects"], ["Memory", "Memory"], ["Rules", "Rules"], ["Sources", "Sources"],
  ["Settings", "Settings"], ["Results", "Results"], ["Ads", "Ads"],
]) {
  assert.equal(placeForName(old)?.page.label, label, `PageHeader name="${old}" still finds its page`);
}
const decide = render("/reviews", createElement(PageHeader, { name: "Decide" }));
has(decide, /<h1[^>]*>All decisions<\/h1>/, "the H1 is the registry name");
has(decide, /data-section-tabs="today"/, "the header ends with the section's tabs");
has(decide, /href="\/"[^>]*>Today</);
has(decide, /href="\/reviews"[^>]*aria-current="page"|aria-current="page"[^>]*href="\/reviews"/, "the open tab is marked");
assert.ok(decide.indexOf("<h1") < decide.indexOf("data-section-tabs"), "tabs sit under the title");
const work = render("/work", createElement(PageHeader, { name: "Work" }));
hasNot(work, /data-section-tabs/, "Work has one page and no tab row");
const lineage = render("/map/lineage/rec_sample", createElement(PageHeader, { name: "Map", title: "Evidence history" }));
has(lineage, /data-back-room/, "the back room cluster shows on its pages");
has(lineage, /aria-current="page"[^>]*>Evidence history<|Evidence history<\/a>/);
const appPage = render("/apps/sample-app-1", createElement(PageHeader, { name: "Portfolio", title: "Sample App 1" }));
has(appPage, />Apps<\/div>/, "an item page names its section above the title");
has(appPage, /data-section-tabs="apps"/);

// ---------- 4. breadcrumb ----------
const crumbs = (path) => breadcrumbFor(path).map((c) => c.label);
assert.deepEqual(crumbs("/"), ["Today"]);
assert.deepEqual(crumbs("/reviews"), ["Today", "All decisions"]);
assert.deepEqual(crumbs("/apps"), ["Apps", "All apps"]);
assert.deepEqual(crumbs("/apps/sample-app"), ["Apps", "All apps", "Sample App"]);
assert.deepEqual(crumbs("/work"), ["Work"]);
assert.deepEqual(crumbs("/work/work_sample"), ["Work", "work_sample"]);
assert.deepEqual(crumbs("/map/lineage/rec_sample"), ["Settings", "Evidence history", "rec_sample"]);
assert.deepEqual(crumbs("/nonsense"), ["Page not found"]);
assert.equal(breadcrumbFor("/reviews")[0].href, "/", "the section crumb leads to the section");
assert.equal(breadcrumbFor("/reviews").at(-1).href, undefined, "the last crumb is where he is, not a link");

// ---------- 5. search ----------
const labelsOf = (groups, id) => (groups.find((g) => g.id === id)?.rows ?? []).map((r) => r.label);
const hrefsOf = (groups, id) => (groups.find((g) => g.id === id)?.rows ?? []).map((r) => r.href);
// Pages by name, earlier name and purpose; the old palette knew only labels.
for (const [query, label] of [
  ["decisions", "All decisions"], ["decide", "All decisions"], ["permissions", "Settings"],
  ["blocked", "Work"], ["portfolio", "All apps"], ["coordination", "Waiting on each other"],
  ["cost per install", "Ads"], ["where knowledge", "Sources"],
]) {
  assert.ok(labelsOf(searchResults(query, null), "pages").includes(label), `"${query}" finds the ${label} page`);
}
const index = buildSearchIndex({
  growth: {
    status: "live",
    value: {
      schema_version: "compound.product_growth.v1",
      apps: [
        { product_id: "product:sample-weather", name: "Sample Weather", aliases: ["skycast"] },
        { product_id: "product:fixture-notes", name: "Fixture Notes", aliases: [] },
      ],
    },
  },
  attention: {
    status: "stale",
    report: {
      groups: [
        { key: "fixture:decision-one", area: "product-results/fixture", band: "needs_you", count: 3, operator_summary: "Approve the new onboarding text for the weather app." },
        { key: "fixture:not-mine", area: "upkeep", band: "agent_work", count: 1, operator_summary: "Rotate the fixture cache." },
      ],
    },
  },
  work: {
    status: "live",
    value: { open: [
      { work_id: "work_fx_one", state: "held", title: "Fix the sync gap in the notes widget" },
      { work_id: "work_fx_two", state: "running", success_predicate: "Weather alerts arrive on time" },
    ] },
  },
  projects: {
    byWork: { work_fx_one: "product:fixture-notes", work_fx_two: "none" },
    projects: [
      { id: "product:fixture-notes", name: "Fixture Notes", kind: "app", open: 1, needYou: 1, inProgress: 0, waitingForCheck: 0, stale: 0 },
      { id: "none", name: "Not linked to a project", kind: "none", open: 1, needYou: 0, inProgress: 1, waitingForCheck: 0, stale: 0 },
    ],
    total: { open: 2, needYou: 1, inProgress: 1, waitingForCheck: 0, stale: 0 },
  },
});
let hits = searchResults("skycast", index);
assert.deepEqual(labelsOf(hits, "apps"), ["Sample Weather"], "an app is found by its alias");
assert.deepEqual(hrefsOf(hits, "apps"), ["/apps/sample-weather"], "the app links through appHref");
hits = searchResults("onboarding text", index);
assert.equal(labelsOf(hits, "decisions").length, 1, "a waiting decision is found by its displayed words");
assert.equal(hrefsOf(hits, "decisions")[0], "/reviews?decision=fixture%3Adecision-one", "the decision links through decideHref");
assert.equal(labelsOf(searchResults("rotate", index), "decisions").length, 0, "only decisions that wait for him");
hits = searchResults("sync gap", index);
assert.deepEqual(labelsOf(hits, "work"), ["Fix the sync gap in the notes widget"], "open work is found by its title");
assert.deepEqual(hrefsOf(hits, "work"), ["/work/work_fx_one"], "work links through workItemHref");
assert.match(hits.find((g) => g.id === "work").rows[0].sub, /^Fixture Notes · /, "a work result names its app");
assert.equal(labelsOf(searchResults("fixture notes", index), "work").length, 1, "work is found by its app's name");
assert.equal(labelsOf(searchResults("weather", index), "work")[0], "Weather alerts arrive on time");
const kinds = searchResults("weather", index).flatMap((g) => g.rows.map((r) => r.kind));
assert.ok(kinds.includes("app") && kinds.includes("decision") && kinds.includes("work"), "one query reaches every kind");
// Before the index lands, every group says it is still reading; never "nothing".
const cold = searchResults("weather", null);
for (const id of ["apps", "decisions", "work"]) {
  assert.match(cold.find((g) => g.id === id)?.note ?? "", /Still reading/, `${id} says it is still reading`);
}
assert.equal(searchResults("weather", index).find((g) => g.id === "apps").note, "", "a landed read has no note");
// No terminal commands among the results; Enter and arrows are handled; Radix dialog keeps focus inside.
const paletteSource = readFileSync(fileURLToPath(new URL("../src/components/CommandK.tsx", import.meta.url)), "utf8");
assert.doesNotMatch(paletteSource, /kind: "cmd"|clipboard/, "search sends nobody to a terminal");
assert.match(paletteSource, /e\.key === "Enter"/);
assert.match(paletteSource, /e\.key === "ArrowDown"/);
assert.match(paletteSource, /<Dialog\.Root/);

// ---------- 6. wrong addresses, failures, loading ----------
const pageModule = async (rel) => (await import(`../src/app/${rel}`)).default;
const notFoundRoot = render("/nonsense", createElement(await pageModule("not-found.tsx")));
has(notFoundRoot, /There is no page at this address/, "the root not-found says what happened");
has(notFoundRoot, /href="\/"[^>]*>Go to Today/, "and leads back to Today");
const notFoundApp = render("/apps/no-such-app", createElement(await pageModule("apps/[slug]/not-found.tsx")));
has(notFoundApp, /No app at this address/);
has(notFoundApp, /href="\/apps"[^>]*>See all apps/, "an unknown app leads to the app list");
const notFoundWork = render("/work/work_missing", createElement(await pageModule("work/[id]/not-found.tsx")));
has(notFoundWork, /No work item opened at this address/);
has(notFoundWork, /could not be read just now/, "it does not claim the item is gone when the read may have failed");
has(notFoundWork, /href="\/work\?lens=table&amp;filter=all"[^>]*>See all work/, "an unknown work item leads to the work list");
const failed = render("/apps", createElement(await pageModule("error.tsx"), { error: Object.assign(new Error("fixture"), { digest: "fixture-digest" }), reset: () => {} }));
has(failed, />Try again</, "a failed page offers Try again");
has(failed, /href="\/"[^>]*>Go to Today/);
hasNot(failed, /fixture<|>fixture /, "the raw error message is not shown");
const loadingFrame = render("/apps", createElement(await pageModule("loading.tsx")));
has(loadingFrame, /data-skeleton="page"/, "the shared loading frame is the neutral page shape");
hasNot(loadingFrame, /minmax\(300px,2fr\)/, "not an earlier Today layout");

// ---------- 7. no floating Ask; quick views in search ----------
const readSrc = (rel) => readFileSync(fileURLToPath(new URL(`../src/${rel}`, import.meta.url)), "utf8");
const exists = (rel) => { try { statSync(fileURLToPath(new URL(`../src/${rel}`, import.meta.url))); return true; } catch { return false; } };
const layoutSource = readSrc("app/layout.tsx");
assert.ok(!exists("components/AskCompound.tsx"), "the Ask Compound button and its text box are gone");
assert.doesNotMatch(layoutSource, /AskCompound/, "the layout mounts no Ask button");
for (const rel of ["app/layout.tsx", "components/Nav.tsx", "components/NavContainer.tsx", "components/SystemBanner.tsx", "components/OperatorConnection.tsx", "components/RefreshControl.tsx"]) {
  assert.doesNotMatch(readSrc(rel), /fixed (?:bottom|right|left)-\d/, `${rel} floats nothing over page content`);
}
const quick = searchResults("", index).find((g) => g.id === "views");
assert.deepEqual(quick?.rows.map((r) => r.label), ["Most important decision", "Work on hold", "Work running now"], "search opens on the quick views");
assert.equal(quick.rows[0].href, "/reviews?decision=fixture%3Adecision-one", "the most important decision opens that decision");
assert.equal(quick.rows[0].sub, "Approve the new onboarding text for the weather app.", "and says which one");
assert.ok(labelsOf(searchResults("why is work blocked", index), "views").includes("Work on hold"), "an old Ask question finds its quick view");
assert.equal(searchResults("", null).find((g) => g.id === "views").rows.length, 2, "before the index lands, the fixed quick views still show");

// ---------- 8. the browser connection lives on Settings ----------
const header = layoutSource.slice(layoutSource.indexOf("<header"), layoutSource.indexOf("</header>"));
assert.doesNotMatch(header, /OperatorConnection/, "the connect control left the top bar");
const connection = readSrc("components/OperatorConnection.tsx");
assert.match(connection, /pathname === "\/settings"/, "it shows on Settings");
assert.match(connection, /not used for anything yet/, "it says honestly that the connection unlocks nothing");
assert.doesNotMatch(connection, /Connect operator/, "no unexplained 'Connect operator'");
const { CONSOLE_ACTS_SENTENCE } = await import("../src/components/OperatorConnection.tsx");
assert.match(CONSOLE_ACTS_SENTENCE, /shows and explains/);
assert.match(CONSOLE_ACTS_SENTENCE, /Acting from it is being built/);

// ---------- 9. header buttons ----------
// The two anchors kept point far below the first screen (measured at 1280 px:
// the app list near 2,000 px, the campaign table near 1,900 px).
const FAR_BELOW = new Set(["#apps-list", "#campaign-results"]);
for (const section of NAV_SECTIONS) {
  const siblings = new Set(section.pages.map((p) => p.href));
  for (const page of section.pages) {
    const next = page.nextAction;
    if (!next) continue;
    assert.ok(!next.href.startsWith("#") || FAR_BELOW.has(next.href), `${page.label}: its button scrolls to what is on screen (${next.href})`);
    assert.ok(!siblings.has(next.href.split(/[?#]/)[0]) || next.href.includes("?"), `${page.label}: its button repeats a tab (${next.href})`);
  }
}
for (const label of ["Today", "All decisions", "Growth gaps", "Results", "All agents", "Memory", "Rules", "Sources", "Models and cost", "Skills and tools", "View library"]) {
  const page = NAV_SECTIONS.flatMap((s) => s.pages).find((p) => p.label === label);
  assert.equal(page.nextAction, null, `${label} has no header button`);
}
const growthHeader = render("/growth", createElement(PageHeader, { name: "Growth" }));
hasNot(growthHeader, /<a [^>]*class="inline-flex min-h-11/, "no decorative button renders");
const passed = render("/growth", createElement(PageHeader, { name: "Growth", action: { label: "Review data connections", href: "/sources" } }));
has(passed, /href="\/sources"[^>]*>Review data connections/, "a page may still pass its own button");
assert.match(readSrc("app/globals.css"), /html \{[^}]*scroll-padding-top: 4\.5rem/, "anchors land below the sticky top bar");

// ---------- 10. the build note ----------
const banner = await import("../src/components/SystemBanner.tsx");
const stale = { status: "stale", installedBuild: "1111111", head: "2222222" };
assert.equal(banner.bannerVisible(stale, null), true, "a real gap shows");
assert.equal(banner.bannerVisible(stale, "2222222"), false, "dismissed for this source version");
assert.equal(banner.bannerVisible(stale, "1111111"), true, "a newer gap shows again after an older dismissal");
assert.equal(banner.bannerVisible({ ...stale, status: "fresh" }, null), false);
assert.equal(banner.bannerVisible({ ...stale, status: "unknown" }, null), false, "unknown is not a gap");
assert.match(banner.BANNER_TEXT, /nothing for you to do/, "it says who handles it");
const bannerSource = readSrc("components/SystemBanner.tsx");
assert.doesNotMatch(bannerSource, /href="\/settings"/, "it no longer leads to a Settings page that says nothing about builds");
assert.match(bannerSource, />\s*Dismiss\s*</, "it can be dismissed");
assert.doesNotMatch(bannerSource, /newer Compound build is available/);

// ---------- 11. small things that misled ----------
hasNot(sidebar, /data-workspace[^>]*href=|href="\/settings"[^>]*>\s*<span[^>]*>c</, "the workspace block is not a link");
hasNot(sidebar, /m7 9 5-5 5 5M7 15l5 5 5-5/, "no switcher chevrons");
const staleApps = apps.map((app, i) => (i === 1 ? { ...app, stale: true } : app));
has(render("/apps", createElement(NavAppLinks, { apps: staleApps, total: staleApps.length })), /data-dot-legend[^>]*>.*a data feed stopped arriving/, "an amber dot is explained");
hasNot(render("/apps", createElement(NavAppLinks, { apps, total: apps.length })), /data-dot-legend/, "no legend when no dot is amber");
const statusSource = readSrc("components/NavContainer.tsx");
assert.match(statusSource, /plainAutonomy\(/, "the status card uses the plain autonomy sentence");
assert.doesNotMatch(statusSource, /autonomy\.detail|compound policy autonomy-halt/, "no jargon line or command tooltip");
assert.match(statusSource, /settingsHref\("safety-permissions"\)/, "the card leads to its Settings section");
assert.match(statusSource, /<InstanceBadge onlyWhenUnpinned \/>/, "the instance badge shows in the sidebar only as a warning");
assert.match(layoutSource, /<OperatorConnection instance=\{<InstanceBadge \/>\} \/>/, "and always on Settings");
// Auto-refresh: remembered, and honoured by PendingRefresh.
const memory = new Map([["compound-auto-refresh", "off"]]);
globalThis.window = { localStorage: { getItem: (k) => memory.get(k) ?? null, setItem: (k, v) => memory.set(k, String(v)) } };
const refresh = await import("../src/components/RefreshControl.tsx");
const t0 = 1_000_000;
assert.equal(refresh.refreshAllowed(t0), false, "auto-refresh off, remembered from this browser, stops timers");
refresh.followManualRefresh(t0);
assert.equal(refresh.refreshAllowed(t0 + 5_000), true, "a manual Refresh follows its reads");
assert.equal(refresh.refreshAllowed(t0 + refresh.MANUAL_FOLLOW_MS + 1), false, "then stops");
refresh.followManualRefresh(null);
refresh.setAutoRefresh(true);
assert.equal(memory.get("compound-auto-refresh"), "on", "the choice is remembered");
assert.equal(refresh.refreshAllowed(t0), true);
delete globalThis.window;
assert.match(readSrc("components/PendingRefresh.tsx"), /refreshAllowed\(Date\.now\(\)\)/, "the loading follow-up honours the choice");
// Depth belongs to Today and Live only.
const { depthAttributeFor } = await import("../src/components/ExperienceBar.tsx");
assert.equal(depthAttributeFor("/work", "glance"), null, "depth chosen on Today hides nothing on Work");
assert.equal(depthAttributeFor("/", "glance"), "glance");
assert.equal(depthAttributeFor("/live", "technical"), "technical");
assert.match(layoutSource, /if\(w==='\/'\|\|w==='\/live'\)\{document\.documentElement\.setAttribute\('data-depth'/, "the first-paint script scopes depth too");
// Tab titles.
const { documentTitleFor } = await import("../src/components/kit/Breadcrumb.tsx");
assert.equal(documentTitleFor(breadcrumbFor("/reviews")), "All decisions · Today · Compound");
assert.equal(documentTitleFor(breadcrumbFor("/work/work_sample", "Fix the sync gap")), "Fix the sync gap · Work · Compound", "an item page's tab names the item");
assert.deepEqual(crumbs("/work/work_sample"), ["Work", "work_sample"], "without a title the id stays");
assert.doesNotMatch(layoutSource, /title: "Compound"/, "no fixed title for every tab");
has(render("/reviews", createElement((await import("../src/components/kit/Breadcrumb.tsx")).Breadcrumb)), /<title>All decisions · Today · Compound<\/title>/, "the breadcrumb renders the tab title");
// An item page does not borrow its list page's purpose line.
const visible = (html) => html.replace(/<[^>]+>/g, " ");
hasNot(visible(appPage), /across every app/, "an app page does not say it covers every app");
has(visible(render("/apps", createElement(PageHeader, { name: "Portfolio" }))), /across every app/, "the list page keeps its purpose");

console.log("shell-cases ok: six sections in his words, every page placed with a tab, one sidebar count, current app shown, earlier header names kept, section › page › item breadcrumb; search finds pages, apps, decisions and work; wrong addresses and failures lead back; nothing floats, quick views in search; browser connection on Settings; header buttons lead somewhere new; build note plain and dismissible; small misleading things fixed");
console.log(table.join("\n"));
