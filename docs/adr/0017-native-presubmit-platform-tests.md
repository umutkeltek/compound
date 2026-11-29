# ADR-0017 Native presubmit platform tests

Accepted.

Native presubmit may move Go test work to a Linux host while the initiating
process holds the proof slot. It chooses once per attempt using the committed
diff, the local and remote Go platforms, and the host probe. A source change
specific to the local platform or a non-test source change that branches on the
platform keeps the attempt local. A successful routed gate also runs its
selected platform-specific and platform-branching tests locally. Each test
process must account for all the packages assigned to it.

The local execution barrier can attest quiescence on its own machine. The
remote slot lock, SSH lifeline, and host timeout bound remote work. The gate
report records those test results as non-certifying presubmit evidence.
Certifying readers keep their existing evidence contract.
