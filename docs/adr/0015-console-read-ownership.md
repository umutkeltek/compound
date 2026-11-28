# ADR-0015 Console read ownership

Accepted.

The console launcher binds one runtime home to a server process. The command reader and the mutation guard each capture the configured home when their module loads. Both use the same path resolver. An absolute default is available for reads. Mutations require an explicit selection.

Render modules in one process share a queue so the combined number of active reads stays bounded. Each queued read retains its submitting reader, which owns the executable, the home and the cache key. A different module may release a slot and start that read. Giving each module its own queue would multiply the number of active children.

During development a module reload can retain entries created by an older reader. The current scheduler runs a callback-free entry only when its key matches the local executable, home and arguments. Otherwise it releases the entry for the owning reader to request again. The production launcher stops the serving process before replacing its build and starts a new process for the selected home. Switching both home and scheduler version inside a running process is outside that lifecycle.

The read-queue fixture fills both process slots, queues a request from a separately loaded reader and checks the child process's home in the settled result. The instance-pin fixture covers explicit selection, default paths and mutation refusal.
