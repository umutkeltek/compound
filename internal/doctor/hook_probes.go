package doctor

import "sync"

func ProbeHooks(keys []string, probe func(string) string) []string {
	details := make([]string, len(keys))
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(4, len(keys)) {
		workers.Go(func() {
			for i := range jobs {
				details[i] = probe(keys[i])
			}
		})
	}
	for i := range keys {
		jobs <- i
	}
	close(jobs)
	workers.Wait()
	return details
}
