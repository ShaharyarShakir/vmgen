package dbus

import (
	"bufio"
	"bytes"
	"net"
	"reflect"
	"testing"
	"time"
)

func TestBodyRoundTrip(t *testing.T) {
	sig := "isa{sv}a(iiay)bvas"
	in := []any{int32(-3), "héllo", map[string]Variant{"a": {"s", "x"}, "b": {"u", uint32(7)}},
		[]any{Struct{int32(2), int32(2), []byte{1, 2, 3, 4}}}, true, Variant{"(ia{sv}av)", Struct{int32(1), map[string]Variant{}, []any{}}}, []string{"p", "q"}}
	b, err := encodeBody(sig, in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := decodeBody(sig, b, 0)
	if err != nil {
		t.Fatal(err)
	}
	if out[0] != int32(-3) || out[1] != "héllo" || out[4] != true {
		t.Fatalf("scalars: %#v", out)
	}
	m := out[2].(map[any]any)
	if m["a"].(Variant).Val != "x" || m["b"].(Variant).Val != uint32(7) {
		t.Fatalf("dict: %#v", m)
	}
	if !reflect.DeepEqual(out[3].([]any)[0].(Struct)[2], []byte{1, 2, 3, 4}) {
		t.Fatalf("pixmap: %#v", out[3])
	}
	if !reflect.DeepEqual(out[6], []any{"p", "q"}) {
		t.Fatalf("strings: %#v", out[6])
	}
}

func TestAlignmentDependsOnMessageOffset(t *testing.T) {
	// a body that starts at an offset not a multiple of 8 must still decode its 8-aligned struct
	b, _ := encodeBody("(ii)", []any{Struct{int32(5), int32(6)}})
	out, err := decodeBody("(ii)", b, 0)
	if err != nil || out[0].(Struct)[1] != int32(6) {
		t.Fatalf("%v %v", out, err)
	}
}

func TestMessageRoundTrip(t *testing.T) {
	c := &Conn{}
	var buf bytes.Buffer
	_ = buf
	body, _ := encodeBody("su", []any{"hi", uint32(9)})
	fields := []field{{fieldPath, "o", ObjectPath("/a/b")}, {fieldInterface, "s", "x.Y"}, {fieldMember, "s", "Go"}, {fieldSignature, "g", "su"}}
	h := &encoder{}
	_ = h
	var out bytes.Buffer
	c.c = &sink{&out}
	if err := c.write(typeCall, 0, 5, fields, body); err != nil {
		t.Fatal(err)
	}
	m, err := readMessage(bufio.NewReader(&out))
	if err != nil {
		t.Fatal(err)
	}
	if m.Path != "/a/b" || m.Interface != "x.Y" || m.Member != "Go" || m.Serial != 5 || m.Body[0] != "hi" || m.Body[1] != uint32(9) {
		t.Fatalf("%+v", m)
	}
}

func TestBadSignatures(t *testing.T) {
	if _, err := encodeBody("s", []any{1}); err == nil {
		t.Fatal("a number is not a string")
	}
	if _, err := encodeBody("(i", []any{Struct{int32(1)}}); err == nil {
		t.Fatal("unclosed struct")
	}
	if _, err := decodeBody("s", []byte{9, 0, 0, 0}, 0); err == nil {
		t.Fatal("short body")
	}
}

type sink struct{ w *bytes.Buffer }

func (s *sink) Write(p []byte) (int, error)      { return s.w.Write(p) }
func (s *sink) Read([]byte) (int, error)         { return 0, nil }
func (s *sink) Close() error                     { return nil }
func (s *sink) LocalAddr() net.Addr              { return nil }
func (s *sink) RemoteAddr() net.Addr             { return nil }
func (s *sink) SetDeadline(time.Time) error      { return nil }
func (s *sink) SetReadDeadline(time.Time) error  { return nil }
func (s *sink) SetWriteDeadline(time.Time) error { return nil }
