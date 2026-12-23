package hub

import "sync"

// bells wake what waits in this process as soon as there is work for it: the
// hub's watch stream of a host (by host ID), and the connector's outbox. The
// files stay the truth and each waiter still looks at them on its own timer,
// so a bell that nobody hears, or that another process could not ring, costs
// a second at most.
var bells = &bellSet{ch: map[string]chan struct{}{}}

const outboxBell = "outbox"

type bellSet struct {
	mu sync.Mutex
	ch map[string]chan struct{}
}

// wait returns a channel that closes at the next ring. Take it before
// looking at the files, so nothing that arrives in between is missed.
func (b *bellSet) wait(name string) <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ch[name] == nil {
		b.ch[name] = make(chan struct{})
	}
	return b.ch[name]
}

func (b *bellSet) ring(name string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if c := b.ch[name]; c != nil {
		close(c)
		delete(b.ch, name)
	}
}
