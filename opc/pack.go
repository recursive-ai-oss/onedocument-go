package opc

import (
	"runtime"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/onedocument/internal/zipio"
)

const (
	// Below this much to compress, goroutines cost more than they save.
	minPackAhead = 64 << 10
	maxPackers   = 8
)

// packer compresses the items of a package on several processors while they
// are written in their order, which leaves the bytes as one processor makes
// them.
type packer struct {
	jobs    []*packJob // by item, nil where an item is written in its turn
	stopped atomic.Bool
	wg      sync.WaitGroup
}

type packJob struct {
	done   chan struct{}
	packed zipio.Packed
	err    error
}

// packAhead starts compressing what has its bytes in memory. It returns nil
// where there is nothing to gain.
func packAhead(zw *zipio.Writer, items []*item, fresh map[*item][]byte) *packer {
	workers := min(runtime.GOMAXPROCS(0), maxPackers)
	if workers < 2 {
		return nil
	}
	type work struct {
		job  *packJob
		h    zipio.Header
		data []byte
	}
	var list []work
	p := &packer{jobs: make([]*packJob, len(items))}
	total := 0
	for i, it := range items {
		data, source, copied := itemContent(it, fresh[it])
		if source != nil || copied {
			continue
		}
		if h := itemHeader(it); h.Method == zipio.Deflate {
			p.jobs[i] = &packJob{done: make(chan struct{})}
			list = append(list, work{p.jobs[i], h, data})
			total += len(data)
		}
	}
	if len(list) < 2 || total < minPackAhead {
		return nil
	}
	var next atomic.Int64
	for range min(workers, len(list)) {
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			for !p.stopped.Load() {
				i := int(next.Add(1)) - 1
				if i >= len(list) {
					return
				}
				w := list[i]
				w.job.packed, w.job.err = zw.Pack(w.h, w.data)
				close(w.job.done)
			}
		}()
	}
	return p
}

// take waits for the compressed content of an item, if it is one of those
// compressed ahead.
func (p *packer) take(i int) (packed zipio.Packed, ok bool, err error) {
	if p == nil || p.jobs[i] == nil {
		return zipio.Packed{}, false, nil
	}
	j := p.jobs[i]
	p.jobs[i] = nil
	<-j.done
	return j.packed, true, j.err
}

// stop ends the goroutines and waits for them, so that nothing reads a part
// once the writing has returned.
func (p *packer) stop() {
	if p != nil {
		p.stopped.Store(true)
		p.wg.Wait()
	}
}
