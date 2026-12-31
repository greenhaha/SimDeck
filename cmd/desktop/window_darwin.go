package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdlib.h>
char *pickDirectory(const char *,const char *);
void runDeck(const char *url);
*/
import "C"
import (
	"unsafe"
)

func showWindow(url string) {
	c := C.CString(url)
	defer C.free(unsafe.Pointer(c))
	C.runDeck(c)
}
func chooseFolder(title, start string) (string, error) {
	t, p := C.CString(title), C.CString(start)
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(p))
	result := C.pickDirectory(t, p)
	if result == nil {
		return "", nil
	}
	defer C.free(unsafe.Pointer(result))
	return C.GoString(result), nil
}
