import { str, type Json } from "@/lib/compound";

export type RunAttempt = {
  id: string;
  workId: string;
  actionIntentId: string;
  actor: string;
  harness: string;
  status: string;
  command: string;
  transcriptRef: string;
  predecessorId: string;
  createdAt: string;
  completedAt: string;
  lastHeartbeatAt: string;
};

/** Pure, fail-soft: drops entries with no id (never fabricates an attempt). */
export function normalizeRunAttempts(raw: unknown): RunAttempt[] {
  if (!Array.isArray(raw)) return [];
  const out: RunAttempt[] = [];
  for (const item of raw) {
    if (!item || typeof item !== "object") continue;
    const a = item as Json;
    const id = str(a.id);
    if (!id) continue;
    out.push({
      id,
      workId: str(a.work_id),
      actionIntentId: str(a.action_intent_id),
      actor: str(a.actor),
      harness: str(a.harness),
      status: str(a.status),
      command: str(a.command),
      transcriptRef: str(a.transcript_ref),
      predecessorId: str(a.predecessor_id),
      createdAt: str(a.created_at),
      completedAt: str(a.completed_at),
      lastHeartbeatAt: str(a.last_heartbeat_at),
    });
  }
  return out;
}

/** Retry depth: predecessor-chain length ending at `attempt` (0 = first try). */
export function retryDepth(attempt: RunAttempt, byId: Map<string, RunAttempt>): number {
  let depth = 0;
  let cur: RunAttempt | undefined = attempt;
  const seen = new Set<string>();
  while (cur && cur.predecessorId && !seen.has(cur.id)) {
    seen.add(cur.id);
    cur = byId.get(cur.predecessorId);
    depth += 1;
    if (depth > 100) break; // cycle guard, never spin
  }
  return depth;
}
