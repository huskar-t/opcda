package dcom

import (
	"context"
	"errors"
	"sync"
)

// Browser retains the interface on which the server stores its browse position.
type Browser struct {
	mu      sync.Mutex
	session *Session
	object  browserObject
	closed  bool
}

func (s *Session) Browser(ctx context.Context) (*Browser, error) {
	return useSession(s, func() (*Browser, error) {
		ref, err := s.c.queryInterface(ctx, s.c.root, browseIID)
		if err != nil {
			return nil, err
		}
		return &Browser{session: s, object: browserObject{s.c, ref}}, nil
	})
}

func useBrowser[T any](b *Browser, use func(browserObject) (T, error)) (T, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		var zero T
		return zero, errors.New("OPC browser is closed")
	}
	return useSession(b.session, func() (T, error) { return use(b.object) })
}

func (b *Browser) Organization(ctx context.Context) (uint32, error) {
	return useBrowser(b, func(o browserObject) (uint32, error) { return o.organization(ctx) })
}

func (b *Browser) Move(ctx context.Context, direction uint32, name string) error {
	_, err := useBrowser(b, func(o browserObject) (struct{}, error) { return struct{}{}, o.move(ctx, direction, name) })
	return err
}

func (b *Browser) ItemID(ctx context.Context, name string) (string, error) {
	return useBrowser(b, func(o browserObject) (string, error) { return o.itemID(ctx, name) })
}

func (b *Browser) Names(ctx context.Context, kind uint32, filter string, vt uint16, rights uint32) ([]string, error) {
	return useBrowser(b, func(o browserObject) ([]string, error) { return o.names(ctx, kind, filter, vt, rights) })
}

func (b *Browser) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	o := b.object
	b.object = browserObject{}
	return o.c.releaseReference(o.ref)
}
