// Package dbus is a small D-Bus client for the session bus: enough to own a name, export objects, call methods
// and read signals. It is written here, not vendored, because the tray needs a dozen method calls.
// Types: y b i u x t s o g v, arrays, structs and dictionaries (a{sv}). Not supported: file descriptors, doubles.
package dbus

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"sort"
)

// ObjectPath is a D-Bus object path ("o").
type ObjectPath string

// Variant is a value with its signature ("v"): Variant{"s", "x"}.
type Variant struct {
	Sig string
	Val any
}

// Struct is a D-Bus struct "(...)"; its fields are in order.
type Struct []any

type encoder struct{ b []byte }

func (e *encoder) pad(n int) {
	for len(e.b)%n != 0 {
		e.b = append(e.b, 0)
	}
}

func (e *encoder) u32(v uint32) {
	e.pad(4)
	e.b = binary.LittleEndian.AppendUint32(e.b, v)
}

// sigEnd returns the length of the first complete type in s.
func sigEnd(s string) (int, error) {
	if s == "" {
		return 0, fmt.Errorf("empty signature")
	}
	switch s[0] {
	case 'a':
		n, err := sigEnd(s[1:])
		return n + 1, err
	case '(', '{':
		closing := byte(')')
		if s[0] == '{' {
			closing = '}'
		}
		i := 1
		for i < len(s) && s[i] != closing {
			n, err := sigEnd(s[i:])
			if err != nil {
				return 0, err
			}
			i += n
		}
		if i >= len(s) {
			return 0, fmt.Errorf("signature %q is not closed", s)
		}
		return i + 1, nil
	case 'y', 'b', 'n', 'q', 'i', 'u', 'x', 't', 's', 'o', 'g', 'v':
		return 1, nil
	}
	return 0, fmt.Errorf("signature %q: type %q is not supported", s, s[0])
}

func (e *encoder) write(sig string, v any) error {
	switch sig[0] {
	case 'y':
		x, ok := v.(byte)
		if !ok {
			return typeErr(sig, v)
		}
		e.b = append(e.b, x)
	case 'b':
		x, ok := v.(bool)
		if !ok {
			return typeErr(sig, v)
		}
		if x {
			e.u32(1)
		} else {
			e.u32(0)
		}
	case 'i':
		x, ok := v.(int32)
		if !ok {
			return typeErr(sig, v)
		}
		e.u32(uint32(x))
	case 'u':
		x, ok := v.(uint32)
		if !ok {
			return typeErr(sig, v)
		}
		e.u32(x)
	case 's', 'o':
		var x string
		switch t := v.(type) {
		case string:
			x = t
		case ObjectPath:
			x = string(t)
		default:
			return typeErr(sig, v)
		}
		e.u32(uint32(len(x)))
		e.b = append(append(e.b, x...), 0)
	case 'g':
		x, ok := v.(string)
		if !ok {
			return typeErr(sig, v)
		}
		e.b = append(append(e.b, byte(len(x))), x...)
		e.b = append(e.b, 0)
	case 'v':
		x, ok := v.(Variant)
		if !ok {
			return typeErr(sig, v)
		}
		if n, err := sigEnd(x.Sig); err != nil || n != len(x.Sig) {
			return fmt.Errorf("variant signature %q is not one type", x.Sig)
		}
		e.b = append(append(e.b, byte(len(x.Sig))), x.Sig...)
		e.b = append(e.b, 0)
		return e.write(x.Sig, x.Val)
	case 'a':
		return e.array(sig[1:], v)
	case '(':
		x, ok := v.(Struct)
		if !ok {
			return typeErr(sig, v)
		}
		e.pad(8)
		inner := sig[1 : len(sig)-1]
		for i := 0; inner != ""; i++ {
			n, err := sigEnd(inner)
			if err != nil {
				return err
			}
			if i >= len(x) {
				return fmt.Errorf("struct %q has too few fields", sig)
			}
			if err := e.write(inner[:n], x[i]); err != nil {
				return err
			}
			inner = inner[n:]
		}
	default:
		return fmt.Errorf("cannot write type %q", sig[0])
	}
	return nil
}

func typeErr(sig string, v any) error { return fmt.Errorf("signature %q does not fit %T", sig, v) }

// array writes a slice ([]any, []string, []byte, ...) or a map as "a"+elem.
func (e *encoder) array(elem string, v any) error {
	align := 4
	switch elem[0] {
	case 'y', 'g', 'v':
		align = 1
	case '(', '{', 'x', 't':
		align = 8
	}
	e.u32(0)
	lenAt := len(e.b) - 4
	e.pad(align)
	start := len(e.b)
	if bs, ok := v.([]byte); ok && elem == "y" {
		e.b = append(e.b, bs...)
	} else {
		rv := reflect.ValueOf(v)
		switch rv.Kind() {
		case reflect.Slice:
			for i := 0; i < rv.Len(); i++ {
				if err := e.write(elem, rv.Index(i).Interface()); err != nil {
					return err
				}
			}
		case reflect.Map:
			if elem[0] != '{' {
				return typeErr("a"+elem, v)
			}
			keys := rv.MapKeys()
			sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
			ks, _ := sigEnd(elem[1:])
			for _, k := range keys {
				e.pad(8)
				if err := e.write(elem[1:1+ks], k.Interface()); err != nil {
					return err
				}
				if err := e.write(elem[1+ks:len(elem)-1], rv.MapIndex(k).Interface()); err != nil {
					return err
				}
			}
		default:
			return typeErr("a"+elem, v)
		}
	}
	binary.LittleEndian.PutUint32(e.b[lenAt:], uint32(len(e.b)-start))
	return nil
}

// encodeBody writes values for a signature such as "isv".
func encodeBody(sig string, vals []any) ([]byte, error) {
	e := &encoder{}
	for i := 0; sig != ""; i++ {
		n, err := sigEnd(sig)
		if err != nil {
			return nil, err
		}
		if i >= len(vals) {
			return nil, fmt.Errorf("signature %q needs more values", sig)
		}
		if err := e.write(sig[:n], vals[i]); err != nil {
			return nil, err
		}
		sig = sig[n:]
	}
	return e.b, nil
}

type decoder struct {
	b   []byte
	pos int // offset within the message, so alignment matches the sender's
	err error
}

func (d *decoder) align(n int) {
	for d.pos%n != 0 {
		d.pos++
	}
}

func (d *decoder) need(n int) bool {
	if d.err == nil && (n < 0 || d.pos+n > len(d.b)) {
		d.err = fmt.Errorf("message ends early")
	}
	return d.err == nil
}

func (d *decoder) u32() uint32 {
	d.align(4)
	if !d.need(4) {
		return 0
	}
	v := binary.LittleEndian.Uint32(d.b[d.pos:])
	d.pos += 4
	return v
}

func (d *decoder) read(sig string) any {
	if d.err != nil {
		return nil
	}
	switch sig[0] {
	case 'y':
		if !d.need(1) {
			return nil
		}
		d.pos++
		return d.b[d.pos-1]
	case 'b':
		return d.u32() != 0
	case 'i':
		return int32(d.u32())
	case 'u':
		return d.u32()
	case 'x', 't':
		d.align(8)
		if !d.need(8) {
			return nil
		}
		v := binary.LittleEndian.Uint64(d.b[d.pos:])
		d.pos += 8
		if sig[0] == 'x' {
			return int64(v)
		}
		return v
	case 's', 'o':
		n := int(d.u32())
		if !d.need(n + 1) {
			return nil
		}
		s := string(d.b[d.pos : d.pos+n])
		d.pos += n + 1
		if sig[0] == 'o' {
			return ObjectPath(s)
		}
		return s
	case 'g':
		if !d.need(1) {
			return nil
		}
		n := int(d.b[d.pos])
		d.pos++
		if !d.need(n + 1) {
			return nil
		}
		s := string(d.b[d.pos : d.pos+n])
		d.pos += n + 1
		return s
	case 'v':
		inner, _ := d.read("g").(string)
		if d.err != nil {
			return nil
		}
		if n, err := sigEnd(inner); err != nil || n != len(inner) {
			d.err = fmt.Errorf("bad variant signature %q", inner)
			return nil
		}
		return Variant{inner, d.read(inner)}
	case 'a':
		elem := sig[1:]
		n := int(d.u32())
		switch elem[0] {
		case 'y', 'g', 'v':
		case '(', '{', 'x', 't':
			d.align(8)
		default:
			d.align(4)
		}
		if !d.need(n) {
			return nil
		}
		end := d.pos + n
		if elem == "y" {
			out := append([]byte(nil), d.b[d.pos:end]...)
			d.pos = end
			return out
		}
		if elem[0] == '{' {
			ks, _ := sigEnd(elem[1:])
			m := map[any]any{}
			for d.pos < end && d.err == nil {
				d.align(8)
				k := d.read(elem[1 : 1+ks])
				m[k] = d.read(elem[1+ks : len(elem)-1])
			}
			return m
		}
		var out []any
		for d.pos < end && d.err == nil {
			out = append(out, d.read(elem))
		}
		return out
	case '(':
		d.align(8)
		inner := sig[1 : len(sig)-1]
		var out Struct
		for inner != "" && d.err == nil {
			n, err := sigEnd(inner)
			if err != nil {
				d.err = err
				return nil
			}
			out = append(out, d.read(inner[:n]))
			inner = inner[n:]
		}
		return out
	}
	d.err = fmt.Errorf("cannot read type %q", sig[0])
	return nil
}

// decodeBody reads the values of a body with the given signature; off is where the body starts in the message.
func decodeBody(sig string, body []byte, off int) ([]any, error) {
	d := &decoder{b: append(make([]byte, off), body...), pos: off}
	var out []any
	for sig != "" {
		n, err := sigEnd(sig)
		if err != nil {
			return nil, err
		}
		out = append(out, d.read(sig[:n]))
		if d.err != nil {
			return nil, d.err
		}
		sig = sig[n:]
	}
	return out, nil
}
