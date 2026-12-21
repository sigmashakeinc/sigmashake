package waylandtl

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

var ErrNoProtocol = errors.New("the compositor does not advertise ext_foreign_toplevel_list_v1")

type Toplevel struct {
	Title      string
	AppID      string
	Identifier string
}

const (
	listInterface = "ext_foreign_toplevel_list_v1"

	displayObj  = 1
	registryObj = 2
	syncOneObj  = 3
	listObj     = 4
	syncTwoObj  = 5

	maxMessage = 1 << 16
	maxGlobals = 4096
	maxHandles = 4096
)

var order = binary.NativeEndian

func List(path string, timeout time.Duration) ([]Toplevel, error) {
	conn, err := net.DialTimeout("unix", path, timeout)
	if err != nil {
		return nil, fmt.Errorf("cannot connect to the Wayland socket %s: %w", path, err)
	}
	defer conn.Close()
	return ListConn(conn, timeout)
}

func ListConn(conn net.Conn, timeout time.Duration) ([]Toplevel, error) {
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return nil, err
	}
	c := &client{conn: conn}
	if err := c.send(displayObj, 1, u32(registryObj)); err != nil {
		return nil, err
	}
	if err := c.send(displayObj, 0, u32(syncOneObj)); err != nil {
		return nil, err
	}
	globals, err := c.collectGlobals()
	if err != nil {
		return nil, err
	}
	g, ok := globals[listInterface]
	if !ok {
		return nil, ErrNoProtocol
	}
	bind := append(u32(g.name), str(listInterface)...)
	bind = append(bind, u32(1)...)
	bind = append(bind, u32(listObj)...)
	if err := c.send(registryObj, 0, bind); err != nil {
		return nil, err
	}
	if err := c.send(displayObj, 0, u32(syncTwoObj)); err != nil {
		return nil, err
	}
	return c.collectToplevels()
}

type global struct {
	name    uint32
	version uint32
}

type client struct {
	conn net.Conn
}

func u32(v uint32) []byte {
	b := make([]byte, 4)
	order.PutUint32(b, v)
	return b
}

func str(s string) []byte {
	n := len(s) + 1
	pad := (4 - n%4) % 4
	b := make([]byte, 4, 4+n+pad)
	order.PutUint32(b, uint32(n))
	b = append(b, s...)
	return append(b, make([]byte, 1+pad)...)
}

func (c *client) send(obj uint32, opcode uint16, body []byte) error {
	msg := make([]byte, 8, 8+len(body))
	order.PutUint32(msg, obj)
	order.PutUint32(msg[4:], uint32(8+len(body))<<16|uint32(opcode))
	msg = append(msg, body...)
	_, err := c.conn.Write(msg)
	return err
}

type message struct {
	obj    uint32
	opcode uint16
	body   []byte
}

func (c *client) read() (message, error) {
	var hdr [8]byte
	if _, err := io.ReadFull(c.conn, hdr[:]); err != nil {
		return message{}, err
	}
	size := int(order.Uint32(hdr[4:]) >> 16)
	if size < 8 || size > maxMessage {
		return message{}, fmt.Errorf("the compositor sent a message of %d bytes", size)
	}
	m := message{obj: order.Uint32(hdr[:4]), opcode: uint16(order.Uint32(hdr[4:]) & 0xffff)}
	m.body = make([]byte, size-8)
	if _, err := io.ReadFull(c.conn, m.body); err != nil {
		return message{}, err
	}
	return m, nil
}

func readStr(b []byte) (string, []byte, error) {
	if len(b) < 4 {
		return "", nil, errors.New("short string")
	}
	n := int(order.Uint32(b))
	b = b[4:]
	if n == 0 {
		return "", b, nil
	}
	padded := (n + 3) &^ 3
	if n > len(b) || padded > len(b) {
		return "", nil, errors.New("string runs past the message")
	}
	return strings.TrimRight(string(b[:n]), "\x00"), b[padded:], nil
}

func displayError(m message) error {
	if m.obj != displayObj || m.opcode != 0 {
		return nil
	}
	if len(m.body) >= 8 {
		if text, _, err := readStr(m.body[8:]); err == nil {
			return fmt.Errorf("the compositor reported a protocol error: %s", text)
		}
	}
	return errors.New("the compositor reported a protocol error")
}

func (c *client) readChecked() (message, error) {
	m, err := c.read()
	if err != nil {
		return message{}, err
	}
	if e := displayError(m); e != nil {
		return message{}, e
	}
	return m, nil
}

func (c *client) collectGlobals() (map[string]global, error) {
	globals := map[string]global{}
	for {
		m, err := c.readChecked()
		if err != nil {
			return nil, err
		}
		if m.obj == syncOneObj && m.opcode == 0 {
			return globals, nil
		}
		recordGlobal(globals, m)
	}
}

func recordGlobal(globals map[string]global, m message) {
	if m.obj != registryObj || m.opcode != 0 || len(m.body) < 4 || len(globals) >= maxGlobals {
		return
	}
	iface, rest, err := readStr(m.body[4:])
	if err != nil || len(rest) < 4 {
		return
	}
	globals[iface] = global{name: order.Uint32(m.body), version: order.Uint32(rest)}
}

type toplevelSet struct {
	ids     []uint32
	handles map[uint32]*Toplevel
}

func (s *toplevelSet) announce(m message) {
	if m.opcode != 0 || len(m.body) < 4 || len(s.handles) >= maxHandles {
		return
	}
	id := order.Uint32(m.body)
	s.handles[id] = &Toplevel{}
	s.ids = append(s.ids, id)
}

func (s *toplevelSet) dispatch(m message) {
	if m.obj == listObj {
		s.announce(m)
		return
	}
	if h := s.handles[m.obj]; h != nil {
		applyHandleEvent(h, m, s.handles)
	}
}

func (s *toplevelSet) live() []Toplevel {
	var out []Toplevel
	for _, id := range s.ids {
		if h := s.handles[id]; h != nil {
			out = append(out, *h)
		}
	}
	return out
}

func (c *client) collectToplevels() ([]Toplevel, error) {
	set := &toplevelSet{handles: map[uint32]*Toplevel{}}
	for {
		m, err := c.readChecked()
		if err != nil {
			return nil, err
		}
		if m.obj == syncTwoObj && m.opcode == 0 {
			return set.live(), nil
		}
		set.dispatch(m)
	}
}

func applyHandleEvent(h *Toplevel, m message, handles map[uint32]*Toplevel) {
	switch m.opcode {
	case 0:
		delete(handles, m.obj)
	case 2, 3, 4:
		s, _, err := readStr(m.body)
		if err != nil {
			return
		}
		switch m.opcode {
		case 2:
			h.Title = s
		case 3:
			h.AppID = s
		case 4:
			h.Identifier = s
		}
	}
}
