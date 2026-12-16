//go:build !unix

package management

import "errors"

func mkfifo(string) error { return errors.New("no named pipes on this system") }
