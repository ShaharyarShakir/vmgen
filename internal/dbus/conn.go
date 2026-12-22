package dbus

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
)

const (
	typeCall   = 1
	typeReturn = 2
	typeError  = 3
	typeSignal = 4

	fieldPath, fieldInterface, fieldMember, fieldErrorName          = 1, 2, 3, 4
	fieldReplySerial, fieldDestination, fieldSender, fieldSignature = 5, 6, 7, 8
)

// Message is one message as read from the bus.
type Message struct {
	Type                                     byte
	Path                                     ObjectPath
	Interface, Member, Sender, Dest, ErrName string
	Sig                                      string
	Serial, ReplySerial                      uint32
	Body                                     []any
	noReply                                  bool
}

// Error is what a handler returns to answer a call with a D-Bus error.
type Error struct{ Name, Text string }

func (e *Error) Error() string { return e.Name + ": " + e.Text }

// Handler answers calls to one object path. It returns the reply's signature and values.
// It runs on the reading goroutine: it must not wait for another bus call.
type Handler func(iface, member string, args []any) (sig string, out []any, err *Error)

// Conn is a connection to the session bus.
type Conn struct {
	c        net.Conn
	wmu      sync.Mutex
	mu       sync.Mutex
	serial   uint32
	pending  map[uint32]chan *Message
	handlers map[ObjectPath]Handler
	signals  func(*Message)
	done     chan struct{}
	// Name is this connection's unique name.
	Name string
}

func busAddress() (string, error) {
	addr := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if addr == "" {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if dir == "" {
			return "", fmt.Errorf("no session bus: DBUS_SESSION_BUS_ADDRESS and XDG_RUNTIME_DIR are not set")
		}
		return dir + "/bus", nil
	}
	for _, part := range strings.Split(addr, ";") {
		rest, ok := strings.CutPrefix(part, "unix:")
		if !ok {
			continue
		}
		for _, kv := range strings.Split(rest, ",") {
			if p, ok := strings.CutPrefix(kv, "path="); ok {
				return p, nil
			}
			if p, ok := strings.CutPrefix(kv, "abstract="); ok {
				return "@" + p, nil
			}
		}
	}
	return "", fmt.Errorf("cannot use the session bus address %q (only unix sockets)", addr)
}

// Session connects to the session bus and says hello.
func Session() (*Conn, error) {
	path, err := busAddress()
	if err != nil {
		return nil, err
	}
	nc, err := net.Dial("unix", path)
	if err != nil {
		return nil, fmt.Errorf("session bus: %w", err)
	}
	if err := authenticate(nc); err != nil {
		nc.Close()
		return nil, err
	}
	c := &Conn{c: nc, pending: map[uint32]chan *Message{}, handlers: map[ObjectPath]Handler{}, done: make(chan struct{})}
	go c.readLoop()
	out, err := c.Call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "Hello", "")
	if err != nil {
		nc.Close()
		return nil, err
	}
	c.Name, _ = out[0].(string)
	return c, nil
}

func authenticate(nc net.Conn) error {
	uid := strconv.Itoa(os.Getuid())
	if _, err := fmt.Fprintf(nc, "\x00AUTH EXTERNAL %s\r\n", hex.EncodeToString([]byte(uid))); err != nil {
		return err
	}
	line, err := bufio.NewReader(io.LimitReader(nc, 512)).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "OK") {
		return fmt.Errorf("session bus refused the login: %q", strings.TrimSpace(line))
	}
	_, err = io.WriteString(nc, "BEGIN\r\n")
	return err
}

// Close ends the connection.
func (c *Conn) Close() error { return c.c.Close() }

// Done is closed when the connection ends.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Handle answers calls to path.
func (c *Conn) Handle(path ObjectPath, h Handler) {
	c.mu.Lock()
	c.handlers[path] = h
	c.mu.Unlock()
}

// OnSignal sets the function that receives signals (it runs on the reading goroutine).
func (c *Conn) OnSignal(fn func(*Message)) {
	c.mu.Lock()
	c.signals = fn
	c.mu.Unlock()
}

func (c *Conn) readLoop() {
	defer close(c.done)
	r := bufio.NewReader(c.c)
	for {
		m, err := readMessage(r)
		if err != nil {
			return
		}
		switch m.Type {
		case typeReturn, typeError:
			c.mu.Lock()
			ch := c.pending[m.ReplySerial]
			delete(c.pending, m.ReplySerial)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		case typeSignal:
			c.mu.Lock()
			fn := c.signals
			c.mu.Unlock()
			if fn != nil {
				fn(m)
			}
		case typeCall:
			c.serve(m)
		}
	}
}

func (c *Conn) serve(m *Message) {
	c.mu.Lock()
	h := c.handlers[m.Path]
	c.mu.Unlock()
	var sig string
	var out []any
	var derr *Error
	if h == nil {
		derr = &Error{"org.freedesktop.DBus.Error.UnknownObject", "no object " + string(m.Path)}
	} else {
		sig, out, derr = h(m.Interface, m.Member, m.Body)
	}
	if m.noReply {
		return
	}
	if derr != nil {
		_ = c.send(typeError, 1, []field{{fieldErrorName, "s", derr.Name}, {fieldReplySerial, "u", m.Serial},
			{fieldDestination, "s", m.Sender}, {fieldSignature, "g", "s"}}, "s", []any{derr.Text})
		return
	}
	fields := []field{{fieldReplySerial, "u", m.Serial}, {fieldDestination, "s", m.Sender}}
	if sig != "" {
		fields = append(fields, field{fieldSignature, "g", sig})
	}
	if err := c.send(typeReturn, 1, fields, sig, out); err != nil {
		_ = c.send(typeError, 1, []field{{fieldErrorName, "s", "org.freedesktop.DBus.Error.Failed"},
			{fieldReplySerial, "u", m.Serial}, {fieldDestination, "s", m.Sender}, {fieldSignature, "g", "s"}}, "s", []any{err.Error()})
	}
}

type field struct {
	code byte
	sig  string
	val  any
}

func (c *Conn) send(typ, flags byte, fields []field, sig string, args []any) error {
	body, err := encodeBody(sig, args)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.serial++
	serial := c.serial
	c.mu.Unlock()
	return c.write(typ, flags, serial, fields, body)
}

func (c *Conn) write(typ, flags byte, serial uint32, fields []field, body []byte) error {
	h := &encoder{}
	h.b = append(h.b, 'l', typ, flags, 1)
	h.b = binary.LittleEndian.AppendUint32(h.b, uint32(len(body)))
	h.b = binary.LittleEndian.AppendUint32(h.b, serial)
	h.u32(0)
	lenAt := len(h.b) - 4
	h.pad(8)
	start := len(h.b)
	for _, f := range fields {
		h.pad(8)
		h.b = append(h.b, f.code)
		if err := h.write("v", Variant{f.sig, f.val}); err != nil {
			return err
		}
	}
	binary.LittleEndian.PutUint32(h.b[lenAt:], uint32(len(h.b)-start))
	h.pad(8)
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := c.c.Write(append(h.b, body...))
	return err
}

func readMessage(r *bufio.Reader) (*Message, error) {
	fixed := make([]byte, 16)
	if _, err := io.ReadFull(r, fixed); err != nil {
		return nil, err
	}
	if fixed[0] != 'l' {
		return nil, fmt.Errorf("big-endian messages are not supported")
	}
	bodyLen := binary.LittleEndian.Uint32(fixed[4:])
	fieldsLen := binary.LittleEndian.Uint32(fixed[12:])
	if bodyLen > 1<<24 || fieldsLen > 1<<16 {
		return nil, fmt.Errorf("message too large")
	}
	hdr := (16 + int(fieldsLen) + 7) &^ 7
	rest := make([]byte, hdr-16+int(bodyLen))
	if _, err := io.ReadFull(r, rest); err != nil {
		return nil, err
	}
	all := append(fixed, rest...)
	m := &Message{Type: fixed[1], Serial: binary.LittleEndian.Uint32(fixed[8:]), noReply: fixed[2]&1 != 0}
	d := &decoder{b: all, pos: 16}
	end := 16 + int(fieldsLen)
	for d.pos < end && d.err == nil {
		d.align(8)
		code, _ := d.read("y").(byte)
		v, _ := d.read("v").(Variant)
		switch code {
		case fieldPath:
			m.Path, _ = v.Val.(ObjectPath)
		case fieldInterface:
			m.Interface, _ = v.Val.(string)
		case fieldMember:
			m.Member, _ = v.Val.(string)
		case fieldErrorName:
			m.ErrName, _ = v.Val.(string)
		case fieldReplySerial:
			m.ReplySerial, _ = v.Val.(uint32)
		case fieldDestination:
			m.Dest, _ = v.Val.(string)
		case fieldSender:
			m.Sender, _ = v.Val.(string)
		case fieldSignature:
			m.Sig, _ = v.Val.(string)
		}
	}
	if d.err != nil {
		return nil, d.err
	}
	if m.Sig != "" {
		body, err := decodeBody(m.Sig, all[hdr:], hdr)
		if err != nil {
			return nil, err
		}
		m.Body = body
	}
	return m, nil
}

// Call calls a method and waits for the answer. sig describes args.
func (c *Conn) Call(dest string, path ObjectPath, iface, member, sig string, args ...any) ([]any, error) {
	ch := make(chan *Message, 1)
	fields := []field{{fieldPath, "o", path}, {fieldMember, "s", member}, {fieldDestination, "s", dest}}
	if iface != "" {
		fields = append(fields, field{fieldInterface, "s", iface})
	}
	if sig != "" {
		fields = append(fields, field{fieldSignature, "g", sig})
	}
	body, err := encodeBody(sig, args)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.serial++
	serial := c.serial
	c.pending[serial] = ch
	c.mu.Unlock()
	if err := c.write(typeCall, 0, serial, fields, body); err != nil {
		return nil, err
	}
	select {
	case m := <-ch:
		if m.Type == typeError {
			text := ""
			if len(m.Body) > 0 {
				text, _ = m.Body[0].(string)
			}
			return nil, &Error{m.ErrName, text}
		}
		return m.Body, nil
	case <-c.done:
		return nil, fmt.Errorf("the session bus closed")
	}
}

// Emit sends a signal from path.
func (c *Conn) Emit(path ObjectPath, iface, member, sig string, args ...any) error {
	fields := []field{{fieldPath, "o", path}, {fieldInterface, "s", iface}, {fieldMember, "s", member}}
	if sig != "" {
		fields = append(fields, field{fieldSignature, "g", sig})
	}
	return c.send(typeSignal, 1, fields, sig, args)
}

// RequestName owns a well-known name; it reports false when another program has it.
func (c *Conn) RequestName(name string) (bool, error) {
	out, err := c.Call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", name, uint32(4)) // do not queue
	if err != nil {
		return false, err
	}
	r, _ := out[0].(uint32)
	return r == 1 || r == 4, nil
}

// AddMatch asks the bus to send signals that fit rule.
func (c *Conn) AddMatch(rule string) error {
	_, err := c.Call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", rule)
	return err
}
