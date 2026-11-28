import { homedir } from "node:os";
import { resolve } from "node:path";

export function resolveConsoleHome(configured: string | undefined) {
  const value = configured?.trim();
  return {
    home: resolve(value || homedir() + "/.compound"),
    explicit: Boolean(value),
  };
}
