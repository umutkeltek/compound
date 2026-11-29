# ADR-0017 Home backup keeps content-addressed blobs apart

Accepted.

Every nightly home archive carried every blob under `artifacts/sha256`, although a blob never changes once it is written. Format `streamed-v4-blobs-apart` writes the v0.3 event-snapshot archive without those blob bodies. It adds one sorted blob list, sealed by the final index, with each blob's path, size, sha256 and mode. A blob is kept apart only when its bytes match its name. Any other file in that folder stays inside the archive.

The blob store is a plain folder of files named by their sha256. The archive code reads and checks it, and the backup job fills it. The job copies only names the store lacks, never overwrites or deletes, and checks every new name by its hash where the store lives. Blobs reach the store before the archive does, so a stored archive never names a missing blob.

Restore and verify take the store. Every listed blob is copied and hashed while it is written. A missing, short, longer or changed blob refuses the restore before publication. The staged home is read again before it is published. Without a store, verify checks only the archive itself, and restore refuses.

The archive reader keeps one code path for every streamed format. Older formats still carry their blobs inside the archive and are read unchanged.

The darwin blob tests fail if a blob is in neither the archive nor the list. They also fail if restore passes without the store or with a missing or wrong blob, or if the index stops sealing the list.
