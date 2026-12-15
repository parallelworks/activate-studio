package main

import (
	"reflect"
	"unsafe"
)

// fieldOf is the field name of the struct v points to, unexported or not, or
// false when v is not a pointer to a struct with that field. A field holding
// a nil pointer or interface is (nil, true). It lets the shell reach parts of
// Wails that Wails keeps to itself (zoom_windows.go).
func fieldOf(v any, name string) (any, bool) {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() || rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return nil, false
	}
	f := rv.Elem().FieldByName(name)
	if !f.IsValid() {
		return nil, false
	}
	f = reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
	if (f.Kind() == reflect.Pointer || f.Kind() == reflect.Interface) && f.IsNil() {
		return nil, true
	}
	return f.Interface(), true
}
