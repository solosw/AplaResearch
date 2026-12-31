package vuepage

import (
	"context"
	"encoding/json"
	"sync"
)

// A drag belongs to one embedded view. The ordinary browser URL shares the
// theme and RPC bridge, but never receives workspace drag events.
type dragFeed struct {
	key    string
	mu     sync.Mutex
	region string
	events chan []byte
}

// DragURL is a private endpoint for host drag events.
func (p *Page) DragURL() string {
	if p.native != nil {
		return ""
	}
	return p.url + "embed-" + p.drag.key
}

// SetDragRegion supplies the local coordinate space before loading the view.
func (p *Page) SetDragRegion(region string) {
	switch region {
	case "left", "center", "right":
	default:
		region = ""
	}
	p.drag.mu.Lock()
	p.drag.region = region
	p.drag.mu.Unlock()
}

func (f *dragFeed) regionName() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.region
}

func (f *dragFeed) connect(ctx context.Context) chan []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ctx.Err() != nil {
		return nil
	}
	f.events = make(chan []byte, 32)
	return f.events
}

func (f *dragFeed) disconnect(events chan []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if events == nil || f.events == events {
		f.events = nil
	}
}

// HasDragHandler reports a live registration, not acceptance of a given type.
func (p *Page) HasDragHandler() bool {
	p.drag.mu.Lock()
	defer p.drag.mu.Unlock()
	return p.drag.events != nil
}

// SendDrag queues one event without waiting for the page. Reserve capacity
// for terminal events even while a slow reader is flooded with pointer moves.
// A false result means the event could not be delivered to a subscriber.
func (p *Page) SendDrag(event any) bool {
	data, err := json.Marshal(event)
	var e struct{ Phase string }
	if err != nil || len(data) > maxBytes || json.Unmarshal(data, &e) != nil {
		return false
	}
	f := p.drag
	f.mu.Lock()
	defer f.mu.Unlock()
	q := f.events
	if q == nil {
		return false
	}
	switch e.Phase {
	case "over":
		if len(q) >= 8 {
			return false
		}
	case "enter", "leave", "cancel":
		if len(q) >= 24 {
			return false
		}
	case "drop":
	default:
		return false
	}
	select {
	case q <- data:
		return true
	default:
		return false
	}
}
