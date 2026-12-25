// Package proctreetest holds the process helpers that tests of the Go hooks share: a process
// group check, a cancel that waits for a fake child to start, a cancel after a delay, and a skip
// for a SIGINT the shell ignores. Only tests import it.
package proctreetest
