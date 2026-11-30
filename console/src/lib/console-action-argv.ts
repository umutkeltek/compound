export function workContinueArgv(workId: string, actor: string): string[] {
  return ["work", "continue", "--actor", actor, "--expect-work", workId, "--until-wait", "--json"];
}

export function sourceIntakeArgv(cardId: string): string[] {
  return ["source", "intake-work-plan", "--card", cardId, "--json"];
}
