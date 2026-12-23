// Package wire is the header the edge puts in front of each connection (PROXY v2 plus the target load balancer),
// and the copy loop used on both sides.
package wire

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"sync/atomic"
	"time"
)

var sig = [12]byte{0x0d, 0x0a, 0x0d, 0x0a, 0x00, 0x0d, 0x0a, 0x51, 0x55, 0x49, 0x54, 0x0a}

const (
	tlvTarget = 0xE0 // first PROXY v2 TLV type reserved for custom use
	maxBody   = 512
)

type Header struct {
	Src, Dst netip.AddrPort
	Target   string // <lb>.<id> this connection is meant for
}

func (h Header) Append(b []byte) ([]byte, error) {
	src, dst := h.Src.Addr().Unmap(), h.Dst.Addr().Unmap()
	if !src.Is4() || !dst.Is4() {
		return nil, errors.New("only IPv4 is supported")
	}
	b = append(append(b, sig[:]...), 0x21, 0x11)
	b = binary.BigEndian.AppendUint16(b, uint16(12+3+len(h.Target)))
	b = append(append(b, src.AsSlice()...), dst.AsSlice()...)
	b = binary.BigEndian.AppendUint16(b, h.Src.Port())
	b = binary.BigEndian.AppendUint16(b, h.Dst.Port())
	b = append(b, tlvTarget)
	b = binary.BigEndian.AppendUint16(b, uint16(len(h.Target)))
	return append(b, h.Target...), nil
}

func Read(r io.Reader) (Header, error) {
	bad := errors.New("bad connection header")
	var f [16]byte
	if _, err := io.ReadFull(r, f[:]); err != nil {
		return Header{}, err
	}
	n := int(binary.BigEndian.Uint16(f[14:]))
	if [12]byte(f[:12]) != sig || f[12] != 0x21 || f[13] != 0x11 || n < 15 || n > maxBody {
		return Header{}, bad
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return Header{}, err
	}
	if b[12] != tlvTarget || int(binary.BigEndian.Uint16(b[13:]))+15 != n {
		return Header{}, bad
	}
	return Header{
		Src:    netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[0:4])), binary.BigEndian.Uint16(b[8:])),
		Dst:    netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[4:8])), binary.BigEndian.Uint16(b[10:])),
		Target: string(b[15:]),
	}, nil
}

// Pipe copies both ways until both sides finish, either fails, or nothing moves in either direction for idle.
// count, if set, is told about every chunk written to a (toA) or to b.
func Pipe(a, b net.Conn, idle time.Duration, count func(toA bool, n int)) {
	var last atomic.Int64
	last.Store(time.Now().UnixNano())
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		defer func() { done <- struct{}{} }()
		buf := make([]byte, 32<<10)
		for {
			src.SetReadDeadline(time.Now().Add(idle))
			n, err := src.Read(buf)
			if n > 0 {
				last.Store(time.Now().UnixNano())
				dst.SetWriteDeadline(time.Now().Add(idle))
				if _, werr := dst.Write(buf[:n]); werr != nil {
					a.Close()
					b.Close()
					return
				}
				last.Store(time.Now().UnixNano())
				if count != nil {
					count(dst == a, n)
				}
			}
			if err == nil {
				continue
			}
			if errors.Is(err, os.ErrDeadlineExceeded) && time.Since(time.Unix(0, last.Load())) < idle {
				continue // the other direction is still busy
			}
			if w, ok := dst.(interface{ CloseWrite() error }); ok && err == io.EOF {
				w.CloseWrite()
				return
			}
			a.Close()
			b.Close()
			return
		}
	}
	go cp(a, b)
	go cp(b, a)
	<-done
	<-done
	a.Close()
	b.Close()
}
