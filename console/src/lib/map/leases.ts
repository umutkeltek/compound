import { consoleReadArgv } from "@/lib/console-read-argv";
import { arr, runJson, str } from "@/lib/compound";

export type Lease = {
  work_id: string;
  by: string;
  claimed_at?: string | number;
};

export async function readLeases(): Promise<Lease[]> {
  const projected = await runJson(consoleReadArgv.workLeases());
  return arr(projected?.leases).map((lease) => ({
    work_id: str(lease.work_id),
    by: str(lease.by),
    claimed_at: lease.claimed_at,
  }));
}
