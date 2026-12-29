package main

/*
#include <stdlib.h>
#include "mac.h"
*/
import "C"

import "unsafe"

func setStatus(text, symbol string) {
	t, s := C.CString(text), C.CString(symbol)
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(s))
	C.mac_set_status(t, s)
}
