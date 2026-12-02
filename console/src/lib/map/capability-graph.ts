import { consoleReadArgv } from "@/lib/console-read-argv";
import { arr, runJson } from "@/lib/compound";

export type CapNode = {
  id: string;
  kind: string;
  name: string;
  triggers?: string[];
  weight?: number;
};

export type CapEdge = {
  kind: string;
  from: string;
  to: string;
  confidence?: number;
  created_at?: string;
};

export type DecisionAuthority = {
  id?: string;
  decision_id?: string;
  authority_ref?: string;
  source_path?: string;
  retires?: string;
};

export async function readCapabilityGraph(): Promise<{
  nodes: CapNode[];
  edges: CapEdge[];
  decisions: DecisionAuthority[];
  mtime: string | null;
}> {
  const projected = await runJson(consoleReadArgv.capabilityGraph());
  return {
    nodes: arr(projected?.nodes) as CapNode[],
    edges: arr(projected?.edges) as CapEdge[],
    decisions: arr(projected?.decisions) as DecisionAuthority[],
    mtime: null,
  };
}
