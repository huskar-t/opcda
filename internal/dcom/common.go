package dcom

import (
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"time"
)

var commonIID = [16]byte{0xe2, 0xfd, 0x1d, 0xf3, 0xb6, 7, 0xd2, 0x11, 0xb2, 0xd8, 0, 0x60, 8, 0x3b, 0xa1, 0xfb}

type commonObject struct {
	c   opcCall
	ref serverReference
}

func (c opcCall) withCommon(ctx context.Context, fn func(commonObject) error) (err error) {
	ref, err := c.queryInterface(ctx, c.root, commonIID)
	if err != nil {
		return err
	}
	defer func() {
		clean, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err = errors.Join(err, c.release(clean, ref))
	}()
	return fn(commonObject{c, ref})
}

func (o commonObject) call(ctx context.Context, op uint16, params []byte, method string) ([]byte, error) {
	return o.c.invoke(ctx, o.ref.IPID, commonIID, op, params, method)
}

func (o commonObject) setLocale(ctx context.Context, locale uint32) error {
	b, err := o.call(ctx, 3, u32s(locale), "SetLocaleID")
	if err == nil && len(b) != 12 {
		err = errors.New("invalid SetLocaleID response")
	}
	return err
}

func (o commonObject) locale(ctx context.Context) (uint32, error) {
	b, err := o.call(ctx, 4, nil, "GetLocaleID")
	if err != nil {
		return 0, err
	}
	if len(b) != 16 {
		return 0, errors.New("invalid GetLocaleID response")
	}
	return binary.LittleEndian.Uint32(b[8:]), nil
}

func (o commonObject) locales(ctx context.Context) ([]uint32, error) {
	b, err := o.call(ctx, 5, nil, "QueryAvailableLocaleIDs")
	if err != nil {
		return nil, err
	}
	le := binary.LittleEndian
	bad := errors.New("invalid QueryAvailableLocaleIDs response")
	if len(b) < 20 {
		return nil, bad
	}
	n := le.Uint32(b[8:])
	if le.Uint32(b[12:]) == 0 && n == 0 && len(b) == 20 {
		return nil, nil
	}
	if n > 256 || len(b) != 24+4*int(n) || le.Uint32(b[12:]) == 0 || le.Uint32(b[16:]) != n {
		return nil, bad
	}
	out := make([]uint32, n)
	for i := range out {
		out[i] = le.Uint32(b[20+4*i:])
	}
	return out, nil
}

func (o commonObject) errorString(ctx context.Context, status uint32) (string, error) {
	b, err := o.call(ctx, 6, u32s(status), "GetErrorString")
	if err != nil {
		return "", err
	}
	if len(b) < 16 || binary.LittleEndian.Uint32(b[8:]) == 0 {
		return "", errors.New("invalid GetErrorString response")
	}
	s, end, err := decodeString(b, 12)
	if err != nil || end != len(b)-4 {
		return "", errors.New("invalid GetErrorString response")
	}
	return s, nil
}

func (o commonObject) setClientName(ctx context.Context, name string) error {
	if len(name) > 512 || strings.ContainsRune(name, 0) {
		return errors.New("invalid OPC client name")
	}
	b, err := o.call(ctx, 7, pad(appendString(nil, name), 4), "SetClientName")
	if err == nil && len(b) != 12 {
		err = errors.New("invalid SetClientName response")
	}
	return err
}
