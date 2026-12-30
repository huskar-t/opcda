package dcom

import (
	"context"
	"errors"
	"sync"

	"github.com/huskar-t/opcda/internal/dcom/auth"
)

var errSessionClosed = errors.New("OPC session is closed")

// Session owns a remote OPC server activation and its IOPCCommon reference.
// Close waits for operations using these references to finish.
type Session struct {
	mu     sync.RWMutex
	c      opcCall
	common commonObject
	closed bool
}

// OpenSession opens a persistent OPC connection to the given class.
func OpenSession(ctx context.Context, address string, clsid [16]byte, credentials auth.Credentials) (*Session, error) {
	c, err := openOPC(ctx, address, clsid, credentials)
	if err != nil {
		return nil, err
	}
	return takeSession(ctx, c)
}

func takeSession(ctx context.Context, c opcCall) (*Session, error) {
	ref, err := c.queryInterface(ctx, c.root, commonIID)
	if err != nil {
		return nil, errors.Join(err, c.releaseReference(c.root))
	}
	return &Session{c: c, common: commonObject{c, ref}}, nil
}

// Close releases the session. Subsequent calls to Close are harmless.
func (s *Session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	defer func() {
		s.c = opcCall{}
		s.common = commonObject{}
	}()
	return errors.Join(s.c.releaseReference(s.common.ref), s.c.releaseReference(s.c.root))
}

func useSession[T any](s *Session, use func() (T, error)) (T, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		var zero T
		return zero, errSessionClosed
	}
	return use()
}

func (s *Session) Status(ctx context.Context) (ServerStatus, error) {
	return useSession(s, func() (ServerStatus, error) { return s.c.getStatus(ctx) })
}

func (s *Session) Locale(ctx context.Context) (uint32, error) {
	return useSession(s, func() (uint32, error) { return s.common.locale(ctx) })
}

func (s *Session) SetLocale(ctx context.Context, locale uint32) error {
	_, err := useSession(s, func() (struct{}, error) {
		return struct{}{}, s.common.setLocale(ctx, locale)
	})
	return err
}

func (s *Session) Locales(ctx context.Context) ([]uint32, error) {
	return useSession(s, func() ([]uint32, error) { return s.common.locales(ctx) })
}

func (s *Session) ErrorString(ctx context.Context, code uint32) (string, error) {
	return useSession(s, func() (string, error) { return s.common.errorString(ctx, code) })
}

func (s *Session) SetClientName(ctx context.Context, name string) error {
	_, err := useSession(s, func() (struct{}, error) {
		return struct{}{}, s.common.setClientName(ctx, name)
	})
	return err
}

func (s *Session) QueryAvailableProperties(ctx context.Context, item string) ([]Property, error) {
	return useSession(s, func() ([]Property, error) {
		if err := validateItems([]string{item}); err != nil {
			return nil, err
		}
		return s.c.queryAvailableProperties(ctx, item)
	})
}

func (s *Session) GetItemProperties(ctx context.Context, item string, ids []uint32) ([]PropertyValue, error) {
	return useSession(s, func() ([]PropertyValue, error) {
		if err := validatePropertyRequest(item, ids); err != nil {
			return nil, err
		}
		return s.c.getItemProperties(ctx, item, ids)
	})
}

func (s *Session) LookupItemIDs(ctx context.Context, item string, ids []uint32) ([]PropertyItemID, error) {
	return useSession(s, func() ([]PropertyItemID, error) {
		if err := validatePropertyRequest(item, ids); err != nil {
			return nil, err
		}
		return s.c.lookupItemIDs(ctx, item, ids)
	})
}
