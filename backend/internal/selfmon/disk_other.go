//go:build !unix

package selfmon

import "errors"

func diskSpace(string) (uint64, uint64, error) {
	return 0, 0, errors.New("disk space is not reported on this platform")
}
