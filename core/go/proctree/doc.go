// Package proctree runs a child process so that the end of its context ends the child, and with it
// the processes it started as far as the Scope says. AfterExit waits for the cancel a terminal
// Ctrl-C is about to bring when it ended a child first.
package proctree
