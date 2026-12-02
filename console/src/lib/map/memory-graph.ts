import { consoleReadArgv } from "@/lib/console-read-argv";
import { runJson } from "@/lib/compound";

export type MemoryNode = {
  id: string;
  entity: string;
  predicate: string;
  object: string;
  confidence?: number;
  position: { x: number; y: number };
};

export type MemoryLink = {
  id: string;
  source: string;
  target: string;
  kind: string;
};

export type EgoGraph = {
  seed: string;
  resolvedAs: string;
  nodes: MemoryNode[];
  links: MemoryLink[];
  truncated: boolean;
  found: boolean;
};

export async function loadMemoryEgoGraph(
  seed: string,
  opts: { maxNodes?: number } = {},
): Promise<EgoGraph> {
  const maxNodes = opts.maxNodes ?? 60;
  const projected = await runJson(consoleReadArgv.memoryGraph(seed, maxNodes));
  if (projected) return projected as unknown as EgoGraph;

  return {
    seed,
    resolvedAs: "private fallback disabled",
    nodes: [],
    links: [],
    truncated: false,
    found: false,
  };
}
