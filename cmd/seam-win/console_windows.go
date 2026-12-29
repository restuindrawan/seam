package main

import "syscall"

// disableQuickEdit stops a click in the console window from starting a text
// selection, which would freeze the program at its next line of output.
func disableQuickEdit() {
	const quickEdit, extendedFlags = 0x40, 0x80
	var mode uint32
	if syscall.GetConsoleMode(syscall.Stdin, &mode) == nil {
		syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleMode").
			Call(uintptr(syscall.Stdin), uintptr(mode&^quickEdit|extendedFlags))
	}
}
