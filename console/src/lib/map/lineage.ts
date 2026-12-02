import { consoleReadArgv } from "@/lib/console-read-argv";
import { getWork, runJson, str } from "@/lib/compound";

export type LineageStep = {
  kind: "source" | "evidence" | "candidate" | "adjudication" | "claim" | "edge" | "work" | "receipt";
  label: string;
  detail?: string;
  timestamp?: string;
  refs: string[];
};

export type Lineage = {
  queryId: string;
  resolvedAs: string;
  found: boolean;
  steps: LineageStep[];
};

export async function traceLineage(queryId: string): Promise<Lineage> {
  const id = queryId.trim();
  const steps: LineageStep[] = [];

  const projected = await runJson(consoleReadArgv.systemLineage(id));
  if (projected) return projected as unknown as Lineage;

  if (id.startsWith("work_")) {
    const resolvedAs = `work ${id}`;
    const work = await getWork(id);
    if (!work) return { queryId: id, resolvedAs, found: false, steps };
    steps.push({
      kind: "work",
      label: id,
      detail: str(work.desired_outcome) || str(work.success_predicate),
      timestamp: str(work.created_at),
      refs: [id],
    });
    return { queryId: id, resolvedAs, found: true, steps };
  }
  return { queryId: id, resolvedAs: "private fallback disabled", found: false, steps };
}
