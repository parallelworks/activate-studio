//go:build !darwin

package index

func cloneFile(src, dst string) error { return copyFile(src, dst) }
