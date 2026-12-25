// Package capbuf keeps the first bytes of a child process's output, which is outside input of any
// size.
package capbuf

import "bytes"

// Writer keeps the first bytes written to it, up to its limit, and drops the rest. The buffer is no
// embedded field: its ReadFrom would take a child's whole output past Write.
type Writer struct {
	limit int
	buf   bytes.Buffer
	cut   bool
}

// New is a Writer that keeps at most limit bytes.
func New(limit int) *Writer { return &Writer{limit: limit} }

// Write keeps what still fits of p. It reports all of p as written, so the child is not stopped.
func (w *Writer) Write(p []byte) (int, error) {
	keep := min(len(p), max(w.limit-w.buf.Len(), 0))
	w.cut = w.cut || keep < len(p)
	w.buf.Write(p[:keep])
	return len(p), nil
}

// String is what was kept.
func (w *Writer) String() string { return w.buf.String() }

// Bytes is what was kept, valid until the next Write.
func (w *Writer) Bytes() []byte { return w.buf.Bytes() }

// Cut reports whether bytes were dropped: the kept text is then not the whole output.
func (w *Writer) Cut() bool { return w.cut }
