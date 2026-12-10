//go:build !unix

package fetchrules

func processUmask() int { return 0 }
