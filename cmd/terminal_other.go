//go:build !linux && !darwin

package cmd

import "os"

// terminalOf cannot find the width of the terminal on this platform.
func terminalOf(stream any) (width int, ok bool) {
	f, isFile := stream.(*os.File)
	if !isFile {
		return 0, false
	}
	info, err := f.Stat()
	return 0, err == nil && info.Mode()&os.ModeCharDevice != 0
}
