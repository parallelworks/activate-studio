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

// setFieldNil sets the pointer, map or interface field name of the struct v
// points to to nil, unexported or not. False when there is no such field of
// such a kind (window_windows.go clears a setting Wails made this way).
func setFieldNil(v any, name string) bool {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() || rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return false
	}
	f := rv.Elem().FieldByName(name)
	if !f.IsValid() {
		return false
	}
	switch f.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Interface:
	default:
		return false
	}
	f = reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
	f.Set(reflect.Zero(f.Type()))
	return true
}

// setFieldUintptr sets the uintptr field name of the struct v points to,
// unexported or not (popup_windows.go gives a web view its window this way).
func setFieldUintptr(v any, name string, x uintptr) bool {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() || rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return false
	}
	f := rv.Elem().FieldByName(name)
	if !f.IsValid() || f.Kind() != reflect.Uintptr {
		return false
	}
	reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem().SetUint(uint64(x))
	return true
}
