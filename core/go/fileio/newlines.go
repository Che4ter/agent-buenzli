package fileio

import "strings"

// Newlines is text with "\n" at every line end: "\r\n" and a lone "\r" become "\n".
func Newlines(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}
