package notifier

import (
	"context"
	"sync"

	"github.com/rjbrown57/cartographer/pkg/log"
)

/* this implemenation should move to it's own package outisde of the backend implementation */

type Notifier struct {
	Subscribers map[int]*Subscriber
	nextID      int
	mu          sync.RWMutex
}

type Subscriber struct {
	Id      int
	Channel chan any
}

// NewNotifier constructs an empty, concurrency-safe subscriber registry.
func NewNotifier() *Notifier {
	return &Notifier{
		Subscribers: make(map[int]*Subscriber),
	}
}

// Subscribe registers and returns a new notification subscriber.
func (n *Notifier) Subscribe() *Subscriber {
	n.mu.Lock()
	defer n.mu.Unlock()

	s := &Subscriber{Id: n.nextID, Channel: make(chan any, 1)}
	n.nextID++
	log.Infof("Add Subscriber %d to notifications", s.Id)
	n.Subscribers[s.Id] = s
	return s
}

// Publish sends a notification to all currently registered subscribers.
func (n *Notifier) Publish(pr any) {
	n.mu.RLock()
	defer n.mu.RUnlock()

	// Update to only publish to type matched channels
	for _, s := range n.Subscribers {
		select {
		case s.Channel <- pr:
		default: // A pending notification already triggers a fresh snapshot.
		}
	}
}

// Unsubscribe waits for cancellation before safely removing and closing a subscriber.
func (n *Notifier) Unsubscribe(ctx context.Context, Id int) {
	// Block until done
	<-ctx.Done()
	n.Remove(Id)
}

// Remove immediately unregisters a stream without waiting for context cancellation.
func (n *Notifier) Remove(Id int) {
	n.mu.Lock()
	defer n.mu.Unlock()

	log.Infof("Unsubscribe %d", Id)
	if subscriber, ok := n.Subscribers[Id]; ok {
		close(subscriber.Channel)
	}
	delete(n.Subscribers, Id)
}
