# ADR-0019 Home cold root for old pack bundles

Accepted.

Pack bundles (`archives/packs/<class>/<bundle>.tar`) are old, immutable store files. They filled the home's disk. A home may now name one second place for them on another disk: `cold_root: /abs/path` in `config/home.yaml`. The root must be absolute and must neither hold nor sit inside the home. The operator creates the folder and puts an empty regular file named `.compound-cold-root` in it. No code creates the root or the marker. The marker tells a mounted disk from an empty mount point on the home's own disk, so nothing is ever written under a root whose marker is missing.

Only the tar moves. Each bundle's index, lookup shards, journal and lock stay in the home, so the home alone says which bundles exist and with which SHA-256 and size. A reader opens the home's tar first, then the cold root's. It verifies every member against the home's index either way.

When the cold root is set but out of reach, a read of a member in a cold bundle fails with `ColdRootMissingError`. That error does not match `fs.ErrNotExist`: the file exists and is only out of reach, so no caller treats it as "not found". Storing bytes again that the index already records as packed, with the same SHA-256 and size, succeeds from the index without a read. New content is stored in the home as before. A pack run refuses, so no bundle lands on the home's disk in the cold root's place, and old files stay loose until the disk is back.

While the cold root is reachable, a pack run writes new tars straight to it. Packing then adds no bytes to the home's disk. So the artifacts class's age floor drops from 30 to 7 days there (`ColdAgeFloor`), and stays 30 days without a cold root. A run with no `--older-than` uses the floor in effect. Tars are published with a hard link, never a rename, so an existing tar is never replaced. Crash recovery cleans temp files on both sides and rolls an unpublished bundle back on either side.

`compound retention pack --class ID --to-cold | --from-cold [--limit N] [--yes]` moves existing tars. It runs dry without `--yes`. It holds the class's pack lock and refuses while a pack is unfinished. Each move copies to a temp name on the far side and checks the SHA-256 and size against the home's index. It publishes without replacing, reads the copy back and checks it again. Only then does it remove the near copy and append a `relocate-cold` or `relocate-home` receipt to `state/retention-receipts/pack.jsonl`. An existing far copy finishes the move only when it matches the index. Otherwise both copies stay for review. The move back (the undo) needs the home's disk to keep 20 GiB free after the bundle lands.

The blobs-apart backup (ADR-0017) lists each tar kept on the cold root apart, by its SHA-256 from the home's index, with mode 0600. The list stays the same whether or not the disk is mounted. `home verify --blob-list-out` prints a third field for such a tar: the absolute path to send it from. The blob store still names every blob by its SHA-256, and a restore puts the tars back inside the restored home. The backup job sends a missing source as missing, so the store's check fails loudly.

A search index lane folder moved to another disk sits behind a folder link. When the link's target is missing, query, index and shard reads fail with `ErrIndexFolderUnreachable` and create nothing.

The tests fail if a cold bundle is written to the home, if a read with the cold root gone reports "not found" or other bytes, if a new store write needs the cold root, if anything is written under a root with no marker, if a move skips its checks or receipts, or if the backup or restore loses a cold tar.
