import { consoleReadArgv } from "@/lib/console-read-argv";
import { arr, num, runJson, str, type Json } from "@/lib/compound";

export async function getCapabilityAuthority(): Promise<Json | null> {
  return runJson(consoleReadArgv.capabilityAuthority());
}

export async function getProductAuthority(): Promise<Json | null> {
  return runJson(consoleReadArgv.productAuthority());
}

export async function getRouteAuthority(): Promise<Json | null> {
  return runJson(consoleReadArgv.routeEvidence());
}

export type LedgerStats = {
  entities: number;
  claims: number;
  edges: number;
  evidence: number;
  routeEvidence: number;
  noPromote: number;
  knowledgeImports: number;
};

export async function getSystemStatsProjection(): Promise<Json | null> {
  return runJson(consoleReadArgv.systemStats());
}

export async function getLedgerStats(stats?: Json | null): Promise<LedgerStats> {
  const projected = stats === undefined ? await getSystemStatsProjection() : stats;
  return {
    entities: num(projected?.entities),
    claims: num(projected?.claims),
    edges: num(projected?.edges),
    evidence: num(projected?.evidence),
    routeEvidence: num(projected?.route_evidence),
    noPromote: num(projected?.no_promote),
    knowledgeImports: num(projected?.knowledge_imports),
  };
}

export async function getKnowledgeSourceCount(stats?: Json | null): Promise<number> {
  const projected = stats === undefined ? await getSystemStatsProjection() : stats;
  return num(projected?.knowledge_sources);
}

/** Names of the active capture sources (for the capture node's evidence list). */
export async function getKnowledgeSourceKinds(stats?: Json | null): Promise<string[]> {
  const projected = stats === undefined ? await getSystemStatsProjection() : stats;
  return arr(projected?.knowledge_source_kinds).map(str).filter(Boolean);
}

export async function getIntakeRepoCount(stats?: Json | null): Promise<number> {
  const projected = stats === undefined ? await getSystemStatsProjection() : stats;
  return num(projected?.intake_repos);
}

export { num };
