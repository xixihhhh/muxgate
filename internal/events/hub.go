package events

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"

	"github.com/xixihhhh/muxgate/internal/media"
)

type subscriber struct {
	ch            chan media.SSEEvent
	projectFilter string
}

// Hub is a non-blocking, bounded pub/sub broadcast hub powering /v1/events SSE streams.
type Hub struct {
	mu   sync.RWMutex
	subs map[uint64]*subscriber
	next uint64
}

func NewHub() *Hub {
	return &Hub{
		subs: make(map[uint64]*subscriber),
	}
}

// Subscribe registers a listener optionally filtered to a single projectID.
// Calling the returned cancel function unsubscribes and closes the channel cleanly.
func (h *Hub) Subscribe(projectFilter string) (<-chan media.SSEEvent, func()) {
	h.mu.Lock()
	h.next++
	id := h.next
	sub := &subscriber{
		ch:            make(chan media.SSEEvent, 64),
		projectFilter: projectFilter,
	}
	h.subs[id] = sub
	h.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			h.mu.Lock()
			if s, ok := h.subs[id]; ok {
				delete(h.subs, id)
				close(s.ch)
			}
			h.mu.Unlock()
		})
	}
	return sub.ch, cancel
}

// Publish fans out an event to all matching subscribers without ever blocking the caller.
func (h *Hub) Publish(evType, projectID string, data any) {
	if h == nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if len(h.subs) == 0 {
		return
	}
	// The publisher still owns the job here. Freeze nested slices/maps before
	// returning control to a worker that may immediately change them.
	snapshot, err := json.Marshal(data)
	if err != nil {
		return
	}
	ev := media.SSEEvent{
		ID:        newEventID(),
		Type:      evType,
		ProjectID: projectID,
		Timestamp: time.Now().UTC(),
		Data:      json.RawMessage(snapshot),
	}
	for _, sub := range h.subs {
		if sub.projectFilter != "" && ev.ProjectID != "" && sub.projectFilter != ev.ProjectID {
			continue
		}
		select {
		case sub.ch <- ev:
		default:
			// Drop oldest-overflow protection: never stall engine on slow SSE consumer
		}
	}
}

// SubscriberCount returns the number of active SSE subscribers.
func (h *Hub) SubscriberCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs)
}

func newEventID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "evt_" + hex.EncodeToString(b[:])
}
