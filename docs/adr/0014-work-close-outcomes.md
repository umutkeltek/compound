# ADR-0014 Work close outcomes

Accepted.

The work envelope owns the vocabulary of states that close a work item. Go embeds the list in internal/envelope/work-close-outcomes.json. Each reader decides whether its input format permits surrounding whitespace before checking membership. The work store owns legal transitions, policy and the proof required for each transition.

A receipt records the effect of closing work. A cancelled item can yield a no_op receipt and an abandoned attempt. Those records have their own status vocabularies. The machine containment reader also recognizes the historical closed spelling when deciding whether it can attach a receipt.

Keeping the vocabulary as a small data file lets the console consume the same values without a runtime query. The alternatives were a second hand-maintained UI list or moving the work store into a shared service. The former requires coordinated edits and the latter adds an execution dependency to presentation.

The attempt store translates work closure into an execution status. The work store uses that translation when closing, recovering or checking execution history. Panel-owned attempts can report their own valid execution status for the same work outcome.

The ordered transition table lives with the work store in internal/work/transitions.json. The store and console both consume those edges. A legal edge describes a possible transition. The store checks authority, the current lease, reservations and proof when it acts. The console filters actions that need an executor identity. Unknown states offer no transitions.

Both shared files select the console checks and governance-core proof when changed. A full presubmit retains the governance classification even when another file independently requires every package. Development and presubmit select the TypeScript check. Canonical proof selects the console suite over the committed range, including renames and deletions.
