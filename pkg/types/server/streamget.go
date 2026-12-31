package server

import (
	"errors"
	"time"

	"google.golang.org/grpc"

	proto "github.com/rjbrown57/cartographer/pkg/proto/cartographer/v1"
)

// getStreamNotes returns a namespace-scoped snapshot of notes for stream responses.
func (c *CartographerServer) getStreamNotes(ns string) []*proto.Note {
	c.mu.RLock()
	notes := c.nsCache.GetNotes(ns)
	c.mu.RUnlock()
	return notes
}

// StreamGet streams namespace-scoped note snapshots to the client when cache updates are published.
func (c *CartographerServer) StreamGet(in *proto.CartographerStreamGetRequest, stream grpc.ServerStreamingServer[proto.CartographerStreamGetResponse]) error {

	// https://grpc.io/docs/languages/go/basics/#server-side-streaming-rpc

	ns, err := proto.GetNamespace(in.GetRequest().GetNamespace())
	if err != nil {
		return errors.New("invalid namespace supplied")
	}

	notifier := c.Notifier.Subscribe()
	defer c.Notifier.Remove(notifier.Id)
	s := proto.CartographerStreamGetResponse{
		Response: proto.NewCartographerResponse(),
	}

	s.Response.Namespace = ns
	s.Response.Notes = c.getStreamNotes(ns)

	if err := stream.Send(&s); err != nil {
		return err
	}

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stream.Context().Done():
			return stream.Context().Err()
		case <-ticker.C:
			if err := checkStreamRead(stream.Context()); err != nil {
				return err
			}
			continue
		case _, ok := <-notifier.Channel:
			if !ok {
				return nil
			}
		}

		// Rebuild the response snapshot each tick to avoid duplicating notes.
		s.Response.Notes = c.getStreamNotes(ns)

		if err := stream.Send(&s); err != nil {
			return err
		}
	}
}
