// Package plist implements the property-list object model and the XML
// external representation used by XBPS (NetBSD proplib, as vendored in
// xbps under lib/portableproplib).
//
// The goal is byte-for-byte compatibility with what proplib writes and
// the same leniency in what it reads: package databases, repository
// indexes and binary package metadata written by the C xbps must load
// here, and files written here must be indistinguishable from the ones
// the C xbps writes.
//
// Two properties of proplib are load-bearing and are kept:
//
//   - a dictionary iterates in strcmp(3) order of its keys, never in
//     insertion order. xbps relies on that order for the output of
//     almost every listing command.
//   - numbers are signed or unsigned 64-bit, and the distinction
//     survives a round trip (unsigned prints in decimal, "0x" input is
//     unsigned).
package plist

import (
	"bytes"
	"iter"
	"slices"
	"strings"
)

// Type identifies the kind of an Object, mirroring xbps_object_type().
type Type int

const (
	TypeUnknown Type = iota
	TypeArray
	TypeBool
	TypeData
	TypeDict
	TypeNumber
	TypeString
)

// Object is any property-list value: *Array, Bool, Data, *Dict, Number
// or String. A nil Object has TypeUnknown (see TypeOf).
type Object interface {
	Type() Type
}

// TypeOf returns the type of o, and TypeUnknown for nil, like
// xbps_object_type(NULL).
func TypeOf(o Object) Type {
	if o == nil {
		return TypeUnknown
	}
	switch v := o.(type) {
	case *Array:
		if v == nil {
			return TypeUnknown
		}
	case *Dict:
		if v == nil {
			return TypeUnknown
		}
	}
	return o.Type()
}

// String is a property-list string.
type String string

func (String) Type() Type { return TypeString }

// Bool is a property-list boolean.
type Bool bool

func (Bool) Type() Type { return TypeBool }

// Data is an opaque byte blob, externalized as base64.
type Data []byte

func (Data) Type() Type { return TypeData }

// Number is a 64-bit integer that remembers its signedness, like
// prop_number_t.
type Number struct {
	Unsigned bool
	S        int64
	U        uint64
}

func (Number) Type() Type { return TypeNumber }

// Int returns a signed number object.
func Int(v int64) Number { return Number{S: v} }

// Uint returns an unsigned number object.
func Uint(v uint64) Number { return Number{Unsigned: true, U: v} }

// Int64 returns the value as int64, like prop_number_integer_value().
func (n Number) Int64() int64 {
	if n.Unsigned {
		return int64(n.U)
	}
	return n.S
}

// Uint64 returns the value as uint64, like
// prop_number_unsigned_integer_value().
func (n Number) Uint64() uint64 {
	if n.Unsigned {
		return n.U
	}
	return uint64(n.S)
}

// Array is an ordered list of objects.
type Array struct {
	items []Object
}

func (*Array) Type() Type { return TypeArray }

// NewArray returns an empty array.
func NewArray() *Array { return &Array{} }

// Len returns the number of elements; a nil array has none, as
// xbps_array_count(NULL) is 0.
func (a *Array) Len() int {
	if a == nil {
		return 0
	}
	return len(a.items)
}

// Get returns element i, or nil when out of range.
func (a *Array) Get(i int) Object {
	if a == nil || i < 0 || i >= len(a.items) {
		return nil
	}
	return a.items[i]
}

// GetString returns element i when it is a string.
func (a *Array) GetString(i int) (string, bool) {
	s, ok := a.Get(i).(String)
	return string(s), ok
}

// Add appends o.
func (a *Array) Add(o Object) { a.items = append(a.items, o) }

// AddString appends a string.
func (a *Array) AddString(s string) { a.Add(String(s)) }

// AddFirst prepends o, like xbps_array_add_first().
func (a *Array) AddFirst(o Object) {
	a.items = append(a.items, nil)
	copy(a.items[1:], a.items)
	a.items[0] = o
}

// Set replaces element i; it reports false when i is out of range.
func (a *Array) Set(i int, o Object) bool {
	if a == nil || i < 0 || i >= len(a.items) {
		return false
	}
	a.items[i] = o
	return true
}

// Remove deletes element i.
func (a *Array) Remove(i int) bool {
	if a == nil || i < 0 || i >= len(a.items) {
		return false
	}
	a.items = append(a.items[:i], a.items[i+1:]...)
	return true
}

// Items returns the backing slice. Callers must not retain it across a
// mutation of the array.
func (a *Array) Items() []Object {
	if a == nil {
		return nil
	}
	return a.items
}

// Strings returns the string elements, skipping anything else.
func (a *Array) Strings() []string {
	if a == nil {
		return nil
	}
	out := make([]string, 0, len(a.items))
	for _, o := range a.items {
		if s, ok := o.(String); ok {
			out = append(out, string(s))
		}
	}
	return out
}

// Dict is a string-keyed dictionary that iterates in byte order of its
// keys, which is the order proplib keeps its entries in.
type Dict struct {
	ents []entry // sorted by key
}

type entry struct {
	key string
	val Object
}

// find returns the place of key, or the one it would have, and whether
// it is there.
func (d *Dict) find(key string) (int, bool) {
	lo, hi := 0, len(d.ents)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		switch c := strings.Compare(d.ents[mid].key, key); {
		case c == 0:
			return mid, true
		case c < 0:
			lo = mid + 1
		default:
			hi = mid
		}
	}
	return lo, false
}

func (*Dict) Type() Type { return TypeDict }

// NewDict returns an empty dictionary.
func NewDict() *Dict { return &Dict{} }

// Len returns the number of entries; a nil dictionary has none.
func (d *Dict) Len() int {
	if d == nil {
		return 0
	}
	return len(d.ents)
}

// Get returns the value for key, or nil.
func (d *Dict) Get(key string) Object {
	if d == nil {
		return nil
	}
	if i, ok := d.find(key); ok {
		return d.ents[i].val
	}
	return nil
}

// Set stores o under key, replacing any previous value. A nil object or
// an empty key is refused, as proplib refuses them.
func (d *Dict) Set(key string, o Object) bool {
	if d == nil || o == nil || key == "" {
		return false
	}
	if n := len(d.ents); n == 0 || d.ents[n-1].key < key {
		// What a file holds comes in this order.
		d.ents = append(d.ents, entry{key, o})
		return true
	}
	i, ok := d.find(key)
	if ok {
		d.ents[i].val = o
	} else {
		d.ents = slices.Insert(d.ents, i, entry{key, o})
	}
	return true
}

// Remove deletes key.
func (d *Dict) Remove(key string) {
	if d == nil {
		return
	}
	if i, ok := d.find(key); ok {
		d.ents = slices.Delete(d.ents, i, i+1)
	}
}

// Keys returns a copy of the keys in iteration order, like
// xbps_dictionary_all_keys(). Being a copy, it is safe to range over
// while mutating the dictionary.
func (d *Dict) Keys() []string {
	if d == nil {
		return nil
	}
	out := make([]string, len(d.ents))
	for i, e := range d.ents {
		out[i] = e.key
	}
	return out
}

// All ranges over the entries in iteration order, without the copy of
// Keys and the lookup of each: the dictionary must not be changed
// meanwhile.
func (d *Dict) All() iter.Seq2[string, Object] {
	return func(yield func(string, Object) bool) {
		if d == nil {
			return
		}
		for _, e := range d.ents {
			if !yield(e.key, e.val) {
				return
			}
		}
	}
}

// GetString returns the string stored under key.
func (d *Dict) GetString(key string) (string, bool) {
	s, ok := d.Get(key).(String)
	return string(s), ok
}

// Str returns the string stored under key, or "" when absent or not a
// string.
func (d *Dict) Str(key string) string {
	s, _ := d.GetString(key)
	return s
}

// GetBool returns the boolean stored under key.
func (d *Dict) GetBool(key string) (bool, bool) {
	b, ok := d.Get(key).(Bool)
	return bool(b), ok
}

// GetNumber returns the number stored under key.
func (d *Dict) GetNumber(key string) (Number, bool) {
	n, ok := d.Get(key).(Number)
	return n, ok
}

// GetArray returns the array stored under key, or nil.
func (d *Dict) GetArray(key string) *Array {
	a, _ := d.Get(key).(*Array)
	return a
}

// GetDict returns the dictionary stored under key, or nil.
func (d *Dict) GetDict(key string) *Dict {
	v, _ := d.Get(key).(*Dict)
	return v
}

// SetString stores a string under key.
func (d *Dict) SetString(key, v string) bool { return d.Set(key, String(v)) }

// SetBool stores a boolean under key.
func (d *Dict) SetBool(key string, v bool) bool { return d.Set(key, Bool(v)) }

// Copy returns a shallow copy: a new dictionary holding the same value
// objects, like prop_dictionary_copy().
func (d *Dict) Copy() *Dict {
	n := NewDict()
	if d == nil {
		return n
	}
	n.ents = append(n.ents, d.ents...)
	return n
}

// Equal reports deep equality, like prop_object_equals(). Numbers
// compare by value when both are non-negative, whatever their
// signedness, as proplib does.
func Equal(a, b Object) bool {
	ta, tb := TypeOf(a), TypeOf(b)
	if ta != tb {
		return false
	}
	switch ta {
	case TypeUnknown:
		return true
	case TypeString:
		return a.(String) == b.(String)
	case TypeBool:
		return a.(Bool) == b.(Bool)
	case TypeData:
		return bytes.Equal(a.(Data), b.(Data))
	case TypeNumber:
		x, y := a.(Number), b.(Number)
		if x.Unsigned == y.Unsigned {
			return x.S == y.S && x.U == y.U
		}
		// Mixed signedness: equal only when the signed one is
		// non-negative and the magnitudes match.
		if x.Unsigned {
			x, y = y, x
		}
		return x.S >= 0 && uint64(x.S) == y.U
	case TypeArray:
		x, y := a.(*Array), b.(*Array)
		if x == y {
			return true
		}
		if len(x.items) != len(y.items) {
			return false
		}
		for i := range x.items {
			if !Equal(x.items[i], y.items[i]) {
				return false
			}
		}
		return true
	case TypeDict:
		x, y := a.(*Dict), b.(*Dict)
		if x == y {
			return true
		}
		if len(x.ents) != len(y.ents) {
			return false
		}
		for i, e := range x.ents {
			if y.ents[i].key != e.key || !Equal(e.val, y.ents[i].val) {
				return false
			}
		}
		return true
	}
	return false
}
