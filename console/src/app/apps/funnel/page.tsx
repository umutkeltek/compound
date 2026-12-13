import { FreshnessChip, HeaderStat, PageHeader } from "@/components/kit";
import { DegradedGrowth, Panel } from "@/components/growth/GrowthKit";
import { FoldedApps, FULL_FUNNEL_NEEDS_NEWER_DATA, FunnelCounts, FunnelLegend, LeakBoard, PortfolioFunnel, boardWindow, funnelAnswer } from "@/components/growth/Funnel";
import { AdsPayback, ChangeList, CountryBoard, DayTimeline, HealthStrip, SourceSplit, WebFunnel } from "@/components/growth/FunnelLens";
import { GROWTH_COMMAND, formatKpi, getGrowth, kpiPeriod } from "@/lib/growth";

export const dynamic = "force-dynamic";

export default async function FunnelPage() {
  const growth = await getGrowth();
  const model = growth.model;
  if (!model) {
    return (
      <div className="flex flex-col gap-6">
        <PageHeader name="Funnel" title="Where do people leave?" action={null} />
        <DegradedGrowth status={growth.status} error={growth.error} />
      </div>
    );
  }
  const board = model.funnelBoard;
  const fresh = <FreshnessChip generatedAt={model.generatedAt} source={GROWTH_COMMAND} />;
  if (!board) {
    return (
      <div className="flex flex-col gap-8">
        <PageHeader name="Funnel" title="Where do people leave?" action={null} answer={FULL_FUNNEL_NEEDS_NEWER_DATA} right={fresh} />
        <Panel title="Each app's funnel today" subtitle="The count at every step the data measures. A dashed cell means nothing measures that step yet.">
          <FunnelCounts apps={model.apps} />
        </Panel>
      </div>
    );
  }
  const window = boardWindow(board);
  const proceeds = model.portfolio.totals.proceeds_usd;
  return (
    <div className="flex flex-col gap-8">
      <PageHeader
        name="Funnel"
        title="Where do people leave?"
        action={null}
        answer={funnelAnswer(board, model.apps)}
        right={fresh}
        stats={
          <>
            <HeaderStat value={board.apps.length} label={board.apps.length === 1 ? "app on the board" : "apps on the board"} />
            {board.tooFew.length ? <HeaderStat value={board.tooFew.length} label="too few visits to judge" /> : null}
            {proceeds?.value != null ? <HeaderStat value={formatKpi(proceeds)} label={`proceeds, ${kpiPeriod(proceeds, model.windowDays)}`} /> : null}
          </>
        }
      />

      {board.lens ? (
        <Panel title="Did anything break this week?" subtitle="Each app's last 7 days against its 4 weeks before. A drop shows here the day Apple's numbers arrive.">
          <HealthStrip lens={board.lens} apps={model.apps} />
        </Panel>
      ) : null}

      <Panel
        title="All apps, one funnel"
        subtitle={`Every app with data${window ? `, ${window}` : ""}. Hover a share to see the people behind it.`}
      >
        <PortfolioFunnel board={board} apps={model.apps} />
      </Panel>

      <Panel
        title="Which leak costs the most?"
        subtitle={`Each app against the middle of your own apps${window ? `, ${window}` : ""}. The leak is the step furthest below that middle, or the one that fell most. Ranked by what fixing it is worth.`}
      >
        <div className="flex flex-col gap-4">
          <LeakBoard board={board} apps={model.apps} />
          <FunnelLegend />
          <FoldedApps board={board} apps={model.apps} />
        </div>
      </Panel>

      {board.lens ? (
        <>
          <Panel title="Every day, every step" subtitle="All apps together: how many saw an app, downloaded it and paid, day by day, with every change marked where it happened.">
            <DayTimeline daily={board.lens.daily} changes={board.lens.changes} apps={model.apps} runs={board.lens.runs} showApp />
          </Panel>

          <Panel title="What changed, and what could be read" subtitle="Newest first. Versions and prices come from Apple's sales report; other changes from the change log agents keep. A downloads reading is only as good as that log: an ads change nobody wrote down (like the Nov 6 Germany pause) is not seen, and listing, web-page and social lines are not read.">
            <ChangeList changes={board.lens.changes} apps={model.apps} runs={board.lens.runs} showApp />
          </Panel>

          {board.lens.ads?.rows.length ? (
            <Panel title="Do the ads pay back?" subtitle={`Ad spend against what people in the same country paid${window ? `, ${window}` : ""}.`}>
              <AdsPayback ads={board.lens.ads} apps={model.apps} showApp />
            </Panel>
          ) : null}

          <div className="grid grid-cols-1 gap-8 2xl:grid-cols-2">
            <Panel title="Where do people come from?" subtitle={`Apple's own split of views and downloads${window ? `, ${window}` : ""}.`}>
              {board.lens.sources ? <SourceSplit sources={board.lens.sources} /> : <p className="text-sm text-muted">Apple has not split views by where they came from yet.</p>}
            </Panel>
            <Panel title="Which countries download and pay?" subtitle={`New downloads and payments by country${window ? `, ${window}` : ""}.`}>
              {board.lens.countries ? <CountryBoard countries={board.lens.countries} /> : <p className="text-sm text-muted">No country numbers yet.</p>}
            </Panel>
          </div>

          {board.lens.web ? (
            <Panel title="From websites to the App Store" subtitle={`All apps: Google and the apps' own sites, then what the App Store saw arrive from websites${window ? `, ${window}` : ""}.`}>
              <WebFunnel web={board.lens.web} />
            </Panel>
          ) : null}
        </>
      ) : null}

      <p className="text-xs text-faint">
        &quot;Your apps&apos; middle&quot; is the middle value across your apps with enough store views. &quot;Worth fixing&quot; assumes the leaking step reaches that middle, or its own rate from the 30 days before, and every later step stays the same. Proceeds are estimates in US dollars.
      </p>
    </div>
  );
}
