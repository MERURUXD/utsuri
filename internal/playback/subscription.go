package playback

import (
	"context"
	"sync"
	"time"
)

type subscription struct {
	out        chan Update
	overflow   chan Update
	stop, done chan struct{}
}

// Subscribe returns ordered updates. Drain through UpdateClosed or call the
// returned function to release any backlog, including after Player.Close.
func (p *Player) Subscribe() (<-chan Update, func()) {
	sub := &subscription{out: make(chan Update, 128), stop: make(chan struct{}), done: make(chan struct{})}
	if p.dispatch(context.Background(), func(s *session) { s.subs[sub] = true }) != nil {
		close(sub.out)
		return sub.out, func() {}
	}
	return sub.out, sync.OnceFunc(func() {
		if p.dispatch(context.Background(), func(s *session) { delete(s.subs, sub); sub.seal() }) != nil {
			<-p.done
		}
		close(sub.stop)
		<-sub.done
	})
}

func (s *session) emit(k UpdateKind) { s.publish(Update{Kind: k, Snapshot: s.Snapshot}) }

func (s *session) publish(u Update) {
	u.At = time.Now()
	for sub := range s.subs {
		if sub.overflow == nil {
			select {
			case sub.out <- u:
				continue
			default:
			}
			// Only a subscriber that exhausts its channel needs a relay. Once it
			// starts, it is the sole sender until the subscriber drains or cancels.
			sub.overflow = make(chan Update)
			go sub.relay()
		}
		sub.overflow <- u
	}
}

func (sub *subscription) seal() {
	if sub.overflow != nil {
		close(sub.overflow)
		return
	}
	close(sub.out)
	close(sub.done)
}

func (sub *subscription) relay() {
	defer close(sub.done)
	defer close(sub.out)
	in := sub.overflow
	var pending []Update
	for in != nil || len(pending) > 0 {
		var out chan Update
		var next Update
		if len(pending) > 0 {
			out = sub.out
			next = pending[0]
		}
		select {
		case <-sub.stop:
			return
		case u, ok := <-in:
			if !ok {
				in = nil
				continue
			}
			n := len(pending)
			if u.Kind == UpdatePosition && n > 0 && pending[n-1].Kind == UpdatePosition {
				pending[n-1] = u
			} else {
				pending = append(pending, u)
			}
		case out <- next:
			pending[0] = Update{}
			pending = pending[1:]
		}
	}
}
