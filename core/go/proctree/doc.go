// Package proctree makes a child process's cancel end the whole tree it started, not only the
// child: on Unix the child leads its own process group and the cancel kills the group, on Windows
// the cancel runs taskkill on the tree.
package proctree
