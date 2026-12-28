package download

import "sync/atomic"

type subscription struct {
	wake, stop, done chan struct{}
	pending          atomic.Int64
}

func (s *subscription) notify() {
	s.pending.Add(1)
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) Subscribe(fn func()) func() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return func() {}
	}
	s := &subscription{wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	m.subs[s] = true
	m.wg.Go(func() {
		defer close(s.done)
		for {
			select {
			case <-s.stop:
				return
			case <-s.wake:
				for range s.pending.Swap(0) {
					select {
					case <-s.stop:
						return
					default:
						fn()
					}
				}
			}
		}
	})
	return func() {
		m.mu.Lock()
		if m.subs[s] {
			delete(m.subs, s)
			close(s.stop)
		}
		m.mu.Unlock()
		<-s.done
	}
}
