# ADR-0016 Full Git object IDs

Accepted.

Work delivery records carry the full object IDs that repository readers, landing and proof preparation use. The envelope package owns their syntax. Its predicate accepts exactly 40 or 64 lowercase hexadecimal characters. A repository with a known object format also checks the width for that format. Callers that require an existing commit or tree resolve its type through Git.

The existing envelope package already defined the field and the predicate. The affected packages already depended on it directly or transitively. Putting the rule in the repository adapter would create a dependency cycle through policy and envelope validation.

Each input reader keeps its existing normalization. Stored source-control review plans accept surrounding whitespace on the head field. Direct proof-scope inputs require the exact spelling. The remote verifier and private-source publisher have 40-character wire formats. Content digests, repository fingerprints and object IDs extracted from prose have their own grammars.

The envelope test covers both widths and malformed input. The source-control plan and proof-scope tests exercise their different whitespace contracts. Repository snapshot tests read both Git object formats.
