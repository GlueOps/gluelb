// Package wire is the header the edge puts in front of each connection, and the copy loop used on both sides.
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

// version is the first byte, so that a later format can be told apart.
const version = 1

// ErrVersion means the edge and the agent do not speak the same format.
var ErrVersion = errors.New("unknown connection header version: upgrade the edges, then the gluelb chart")

// Header tells the agent who the visitor is and which load balancer they want. On the wire: version, IPv4 address (4),
// port (2), length of the target (1), target.
type Header struct {
	Src    netip.AddrPort
	Target string // <lb>.<id>
}

func (h Header) Bytes() ([]byte, error) {
	src := h.Src.Addr().Unmap()
	if !src.Is4() || len(h.Target) > 255 {
		return nil, errors.New("only IPv4 visitors and targets up to 255 characters are supported")
	}
	b := append([]byte{version}, src.AsSlice()...)
	b = binary.BigEndian.AppendUint16(b, h.Src.Port())
	return append(append(b, byte(len(h.Target))), h.Target...), nil
}

func Read(r io.Reader) (Header, error) {
	var f [8]byte
	if _, err := io.ReadFull(r, f[:]); err != nil {
		return Header{}, err
	}
	if f[0] != version {
		return Header{}, ErrVersion
	}
	target := make([]byte, f[7])
	if _, err := io.ReadFull(r, target); err != nil {
		return Header{}, err
	}
	src := netip.AddrPortFrom(netip.AddrFrom4([4]byte(f[1:5])), binary.BigEndian.Uint16(f[5:]))
	return Header{Src: src, Target: string(target)}, nil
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
