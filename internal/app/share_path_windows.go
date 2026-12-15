package app

import (
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

func resolveSharePath(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	// Resolve the open handle so the service needs access to the folder itself,
	// even when its account cannot enumerate the parent directories.
	buf := make([]uint16, 260)
	for {
		n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if n < uint32(len(buf)) {
			resolved := windows.UTF16ToString(buf[:n])
			if networkPath, ok := strings.CutPrefix(resolved, `\\?\UNC\`); ok {
				return `\\` + networkPath, nil
			}
			return strings.TrimPrefix(resolved, `\\?\`), nil
		}
		buf = make([]uint16, n+1)
	}
}
