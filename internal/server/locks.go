package server

import (
	"context"
	"sync"
)

type lockEntry struct {
	token chan struct{}
	users int
}
type lockSet struct {
	mutex   sync.Mutex
	entries map[string]*lockEntry
}

func (locks *lockSet) acquire(ctx context.Context, key string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	locks.mutex.Lock()
	if locks.entries == nil {
		locks.entries = map[string]*lockEntry{}
	}
	entry := locks.entries[key]
	if entry == nil {
		entry = &lockEntry{token: make(chan struct{}, 1)}
		locks.entries[key] = entry
	}
	entry.users++
	locks.mutex.Unlock()
	drop := func() {
		locks.mutex.Lock()
		entry.users--
		if entry.users == 0 {
			delete(locks.entries, key)
		}
		locks.mutex.Unlock()
	}
	select {
	case entry.token <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-entry.token; drop() }) }, nil
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	}
}
