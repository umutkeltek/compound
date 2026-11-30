import { consoleReadArgv } from "@/lib/console-read-argv";
export type Door = {
  id: string;
  label: string;
  argv: string[];
  budgetMs: number;
  readOnly: true;
};

export const DOORS: Door[] = [
  {
    id: "attention",
    label: "Attention",
    argv: consoleReadArgv.attention(),
    budgetMs: 1_000,
    readOnly: true,
  },
  {
    id: "executors",
    label: "Executors",
    argv: consoleReadArgv.executors(),
    budgetMs: 500,
    readOnly: true,
  },
  {
    id: "workbench",
    label: "Workbench",
    argv: consoleReadArgv.workbench(500),
    budgetMs: 1_000,
    readOnly: true,
  },
  {
    id: "workbench-ask",
    label: "Workbench (ask drawer)",
    argv: consoleReadArgv.workbench(100),
    budgetMs: 1_000,
    readOnly: true,
  },
  {
    id: "memory-candidates",
    label: "Memory candidates",
    argv: consoleReadArgv.memoryCandidates(),
    budgetMs: 500,
    readOnly: true,
  },
  {
    id: "operator-authority",
    label: "Operator authority",
    argv: consoleReadArgv.operatorAuthority(),
    budgetMs: 500,
    readOnly: true,
  },
  {
    id: "home-doctor",
    label: "Home doctor",
    argv: consoleReadArgv.homeDoctor(),
    budgetMs: 500,
    readOnly: true,
  },
  {
    id: "stream-snapshot",
    label: "Live stream snapshot",
    argv: consoleReadArgv.streamSnapshot(),
    budgetMs: 500,
    readOnly: true,
  },
];
