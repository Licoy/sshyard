//go:build !unix

package app

import "os"

func openServerBoxKeyFile(path string) (*os.File, error) {
	return os.Open(path)
}
