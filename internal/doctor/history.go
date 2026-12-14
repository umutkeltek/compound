package doctor

import (
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	historyBatchSize    = 256
	historyBatchesAhead = 16
	historyReaders      = 32
)

type historyBatch[T any] struct {
	paths []string
	heads []*T
	done  sync.WaitGroup
}

type historyJob[T any] struct {
	batch *historyBatch[T]
	index int
}

func WalkHistory[T any](base string, visit func(T)) {
	jobs := make(chan historyJob[T], historyBatchSize)
	ordered := make(chan *historyBatch[T], historyBatchesAhead)
	var readers sync.WaitGroup
	for range historyReaders {
		readers.Go(func() {
			var buf []byte
			for job := range jobs {
				var ok bool
				if buf, ok = readHistoryFile(job.batch.paths[job.index], buf); ok {
					var head T
					if json.Unmarshal(buf, &head) == nil {
						job.batch.heads[job.index] = &head
					}
				}
				job.batch.done.Done()
			}
		})
	}
	go func() {
		defer close(jobs)
		defer close(ordered)
		batch := &historyBatch[T]{}
		send := func() {
			batch.heads = make([]*T, len(batch.paths))
			batch.done.Add(len(batch.paths))
			ordered <- batch
			for i := range batch.paths {
				jobs <- historyJob[T]{batch: batch, index: i}
			}
			batch = &historyBatch[T]{}
		}
		_ = filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), ".json") {
				batch.paths = append(batch.paths, path)
				if len(batch.paths) == historyBatchSize {
					send()
				}
			}
			return nil
		})
		if len(batch.paths) > 0 {
			send()
		}
	}()
	for batch := range ordered {
		batch.done.Wait()
		for _, head := range batch.heads {
			if head != nil {
				visit(*head)
			}
		}
	}
	readers.Wait()
}

func readHistoryFile(path string, buf []byte) ([]byte, bool) {
	f, err := os.Open(path)
	if err != nil {
		return buf, false
	}
	defer f.Close()
	buf = buf[:0]
	if info, err := f.Stat(); err == nil && int64(cap(buf)) < info.Size()+512 {
		buf = make([]byte, 0, info.Size()+512)
	}
	for {
		if len(buf) == cap(buf) {
			buf = append(buf, 0)[:len(buf)]
		}
		n, err := f.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if err == io.EOF {
			return buf, true
		}
		if err != nil {
			return buf, false
		}
	}
}
