package network

import (
	"context"
	"errors"
)

func Discover(ctx context.Context, selfID string) ([]Peer, error) {
	d := New(Announcement{ID: selfID})
	d.Search(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	peers, problem := d.List()
	if problem != "" {
		return nil, errors.New(problem)
	}
	return peers, nil
}
