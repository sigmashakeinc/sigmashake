//go:build !windows

package cli

import (
	"os"
	"reflect"
)

func codexSupportedModeBits(mode os.FileMode) os.FileMode {
	return mode.Perm() | mode&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky)
}

func codexFileLinkCount(_ *os.File, info os.FileInfo) (uint64, bool) {
	value, ok := codexSysStructValue(info.Sys())
	if !ok {
		return 0, false
	}
	field := value.FieldByName("Nlink")
	if !field.IsValid() {
		return 0, false
	}
	return codexLinkCountFromField(field)
}

func codexSysStructValue(sys any) (reflect.Value, bool) {
	value := reflect.ValueOf(sys)
	for value.IsValid() && (value.Kind() == reflect.Pointer || value.Kind() == reflect.Interface) {
		if value.IsNil() {
			return value, false
		}
		value = value.Elem()
	}
	if !value.IsValid() || value.Kind() != reflect.Struct {
		return value, false
	}
	return value, true
}

func codexLinkCountFromField(field reflect.Value) (uint64, bool) {
	switch field.Kind() {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		links := field.Uint()
		return links, links > 0
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		links := field.Int()
		if links > 0 {
			return uint64(links), true
		}
	}
	return 0, false
}
