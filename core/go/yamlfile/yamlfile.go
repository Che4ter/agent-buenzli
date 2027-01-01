// Package yamlfile decodes the text of a YAML file that may come from someone else's repository.
package yamlfile

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"go.yaml.in/yaml/v4"
	"go.yaml.in/yaml/v4/plugin/loaderlimits"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
)

const (
	// MaxBytes is the largest text Decode accepts, in bytes. The library takes about 1 KiB of memory and
	// 0.8 µs for each byte of a list of short items (measured 2027-01-01).
	MaxBytes = 1 << 18
	// maxDepth is the deepest nesting Decode accepts (policy: no workflow or hook config comes near).
	maxDepth = 100
)

// SizeError is a text of Size bytes, more than MaxBytes.
type SizeError struct{ Size int }

func (e *SizeError) Error() string {
	return fmt.Sprintf("the text has %d bytes, more than the limit of %d; split the file", e.Size, MaxBytes)
}

// Kind is errkind.TooLarge.
func (e *SizeError) Kind() errkind.Kind { return errkind.TooLarge }

// SyntaxError is a text that is no YAML, or one over the limits on nesting and aliases.
type SyntaxError struct{ err error }

func (e *SyntaxError) Error() string { return e.err.Error() }

func (e *SyntaxError) Unwrap() error { return e.err }

// Kind is errkind.Decode.
func (e *SyntaxError) Kind() errkind.Kind { return errkind.Decode }

// Decode decodes the first document of data into v, a pointer; a text without one leaves v as it is.
func Decode(data []byte, v any) error {
	if len(data) > MaxBytes {
		return &SizeError{Size: len(data)}
	}
	loader, err := yaml.NewLoader(bytes.NewReader(data), yaml.WithPlugin(loaderlimits.New(loaderlimits.DepthValue(maxDepth))))
	if err != nil {
		return err
	}
	if err := loader.Load(v); err != nil && !errors.Is(err, io.EOF) {
		return &SyntaxError{err}
	}
	return nil
}
