package session

import (
	"container/list"
	"sync"
)

// 256 is comfortably above the typical PR file count so cache hits dominate,
// while keeping worst-case memory bounded for long-lived daemons that switch
// between many large PRs.
const remoteFileCacheCap = 256

type bytesLRU struct {
	mu    sync.Mutex
	cap   int
	ll    *list.List
	index map[string]*list.Element
}

type lruItem struct {
	key string
	val []byte
}

func newBytesLRU(cap int) *bytesLRU {
	if cap <= 0 {
		cap = 1
	}
	return &bytesLRU{
		cap:   cap,
		ll:    list.New(),
		index: make(map[string]*list.Element, cap),
	}
}

func (c *bytesLRU) Get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.index[key]
	if !ok {
		return nil, false
	}
	c.ll.MoveToFront(e)
	return e.Value.(*lruItem).val, true
}

func (c *bytesLRU) Put(key string, val []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.index[key]; ok {
		e.Value.(*lruItem).val = val
		c.ll.MoveToFront(e)
		return
	}
	e := c.ll.PushFront(&lruItem{key: key, val: val})
	c.index[key] = e
	for c.ll.Len() > c.cap {
		oldest := c.ll.Back()
		if oldest == nil {
			break
		}
		c.ll.Remove(oldest)
		delete(c.index, oldest.Value.(*lruItem).key)
	}
}

func (c *bytesLRU) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}
