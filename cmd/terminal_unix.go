//go:build linux || darwin

package cmd

import (
	"os"
	"syscall"
	"unsafe"
)

// terminalOf asks the kernel for the size of the terminal behind stream, which
// only works if there is one. Unlike checking for a character device, this is
// not fooled by /dev/null.
func terminalOf(stream any) (width int, ok bool) {
	f, isFile := stream.(*os.File)
	if !isFile {
		return 0, false
	}
	var size struct{ rows, cols, xpixel, ypixel uint16 }
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&size)))
	return int(size.cols), errno == 0
}
