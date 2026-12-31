package mpv

import (
	"context"
	"errors"
	"strings"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/playback"
)

// Keep draining the native queue even when the consumer stops reading.
func (b *Backend) forward() {
	defer close(b.events)
	var pending []playback.Event
	for {
		var out chan playback.Event
		var next playback.Event
		if len(pending) > 0 {
			out = b.events
			next = pending[0]
		}
		select {
		case <-b.closing:
			return
		case e := <-b.in:
			if e.Kind == playback.EventPosition && len(pending) > 0 && pending[len(pending)-1].Kind == e.Kind {
				pending[len(pending)-1] = e
			} else {
				pending = append(pending, e)
			}
		case out <- next:
			if next.Kind == playback.EventShutdown {
				return
			}
			pending[0] = playback.Event{}
			pending = pending[1:]
		}
	}
}

func (b *Backend) loop() {
	for {
		select {
		case <-b.closing:
			return
		default:
		}
		e := b.a.wait(b.h, -1)
		if e.ID == 2 && b.options.LogFunc != nil {
			msg := (*logMessage)(e.Data)
			b.options.LogFunc(cstring(msg.Prefix) + ": " + strings.TrimSpace(cstring(msg.Text)))
			continue
		}
		var v playback.Event
		if b.with(context.Background(), func() error { v = b.translate(e); return nil }) != nil {
			return
		}
		if v.Kind != 0 {
			select {
			case b.in <- v:
			case <-b.closing:
				return
			}
			if v.Kind == playback.EventShutdown {
				return
			}
		}
	}
}

// position is negative when mpv cannot tell, as playback.Event requires.
func (b *Backend) position() time.Duration {
	if b.str("time-pos") == "" {
		return -1
	}
	return max(0, seconds(b.number("time-pos")))
}

func (b *Backend) translate(e *event) playback.Event {
	v := playback.Event{Generation: b.current}
	switch e.ID {
	case 1, 24: // Shutdown or native queue overflow: attribution is no longer safe.
		v.Kind = playback.EventShutdown
		v.Generation = b.latest
	case 5: // COMMAND_REPLY
		if !b.started || e.Userdata != uint64(b.current) {
			return v
		}
		if e.Error >= 0 {
			b.requested = true
			return v
		}
		// The seek was refused: report where playback really is.
		v.Kind = playback.EventSeeked
		v.Position = b.position()
	case 6: // START_FILE
		id := *(*int64)(e.Data)
		item, ok := b.entries[id]
		b.current, b.started = item.generation, ok
		// A rapid replacement can remove an entry before it ever starts,
		// so no END_FILE will come for those earlier playlist IDs.
		for old := range b.entries {
			if old < id {
				b.releaseEntry(old)
			}
		}
		b.requested = false
		b.seeking = false
	case 7: // END_FILE
		end := (*endFile)(e.Data)
		item, ok := b.entries[end.ID]
		if !ok {
			return v
		}
		b.releaseEntry(end.ID)
		gen := item.generation
		v.Generation = gen
		v.Kind = playback.EventEnded
		if b.current == gen {
			b.started = false
			b.current = 0
			b.seeking = false
		}
		switch end.Reason {
		case 0:
			v.Outcome = playback.OutcomeEOF
		case 2, 3:
			v.Outcome = playback.OutcomeStopped
		default:
			v.Outcome = playback.OutcomeError
			v.Err = b.check(end.Error, "end file")
			if v.Err == nil {
				v.Err = domain.E(domain.CodeOpenFailed, "end file", errors.New("unexpected end or playlist redirect"))
			}
		}
	case 8: // FILE_LOADED
		if !b.started {
			return v
		}
		v.Kind = playback.EventLoaded
		v.Duration = seconds(b.number("duration"))
	case 20: // SEEK
		// File start and track changes can also generate seek/restart pairs.
		b.seeking = b.requested
		if !b.requested && b.started {
			v.Kind = playback.EventJumped
		}
	case 21: // PLAYBACK_RESTART
		if b.seeking {
			b.requested = false
			b.seeking = false
			v.Kind = playback.EventSeeked
			v.Position = b.position()
		}
	case 22: // PROPERTY_CHANGE
		if !b.started {
			return v
		}
		p := (*property)(e.Data)
		switch e.Userdata {
		case 1:
			if p.Format == formatDouble {
				v.Kind = playback.EventPosition
				v.Position = seconds(*(*float64)(p.Data))
			}
		case 2, 3:
			if p.Format == formatFlag {
				v.Kind = playback.EventPaused
				if e.Userdata == 3 {
					v.Kind = playback.EventBuffering
				}
				v.Flag = *(*int32)(p.Data) != 0
			}
		case 4:
			v.Kind = playback.EventTracksChanged
		}
	}
	return v
}
