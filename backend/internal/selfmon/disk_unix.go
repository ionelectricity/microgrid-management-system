//go:build unix

package selfmon

import "golang.org/x/sys/unix"

// diskSpace returns the bytes available to unprivileged users and the size
// of the file system holding dir.
func diskSpace(dir string) (free, total uint64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, 0, err
	}
	bs := uint64(st.Bsize) //nolint:gosec // block sizes are positive
	return uint64(st.Bavail) * bs, uint64(st.Blocks) * bs, nil
}
