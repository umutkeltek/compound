package home

import (
	"runtime"
	"sync"
	"sync/atomic"
)

const maxConcurrentReads = 8

func ReadConcurrently(count int, read func(int)) {
	readers := min(maxConcurrentReads, max(2, runtime.GOMAXPROCS(0)), count)
	if readers <= 1 {
		for i := range count {
			read(i)
		}
		return
	}
	var next atomic.Int64
	var group sync.WaitGroup
	for range readers {
		group.Go(func() {
			for i := int(next.Add(1)) - 1; i < count; i = int(next.Add(1)) - 1 {
				read(i)
			}
		})
	}
	group.Wait()
}
