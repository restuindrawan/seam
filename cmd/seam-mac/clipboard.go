package main

/*
#include <stdlib.h>
#include "mac.h"
*/
import "C"

import (
	"errors"
	"sync/atomic"
	"time"
	"unsafe"

	"seam/internal/clip"
	"seam/internal/link"
)

// pasteboard is a Mac clipboard; the empty name is the normal one.
type pasteboard struct{ name string }

func (p pasteboard) cname() (*C.char, func()) {
	if p.name == "" {
		return nil, func() {}
	}
	s := C.CString(p.name)
	return s, func() { C.free(unsafe.Pointer(s)) }
}

// clipBlocked says whether macOS keeps Seam from reading the clipboard. The
// menu uses this copy because asking macOS can take as long as its own alert
// stays open.
var clipBlocked atomic.Bool

var lastAsked time.Time // used only by the Syncer

func checkBlocked() bool {
	lastAsked = time.Now()
	clipBlocked.Store(C.mac_clip_blocked() != 0)
	return clipBlocked.Load()
}

func (p pasteboard) Count() int64 {
	if p.name == "" && time.Since(lastAsked) > time.Second {
		checkBlocked()
	}
	name, free := p.cname()
	defer free()
	return int64(C.mac_clip_count(name))
}

func (p pasteboard) Read() (link.Clip, bool, error) {
	if p.name == "" && checkBlocked() {
		return link.Clip{}, false, nil
	}
	name, free := p.cname()
	defer free()
	var (
		kind C.int
		data unsafe.Pointer
		size C.size_t
	)
	switch C.mac_clip_read(name, &kind, &data, &size) {
	case 0:
		return link.Clip{}, false, nil
	case -1:
		return link.Clip{}, false, clip.ErrEmpty
	}
	defer C.free(data)
	return link.Clip{Kind: link.ClipKind(kind), Data: append([]byte(nil), unsafe.Slice((*byte)(data), int(size))...)}, true, nil
}

func (p pasteboard) Write(c link.Clip) error {
	name, free := p.cname()
	defer free()
	if len(c.Data) == 0 || C.mac_clip_write(name, C.int(c.Kind), unsafe.Pointer(&c.Data[0]), C.size_t(len(c.Data))) == 0 {
		return errors.New("macOS did not accept the data")
	}
	return nil
}
