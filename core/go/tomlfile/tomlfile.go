// Package tomlfile decodes the text of a TOML file that may come from someone else's repository.
// The TOML library needs time and memory that grow with the square of a key's depth or length, and
// stack for every open array, so a small file can take a machine down. Decode refuses such a text
// before the library sees it.
package tomlfile

import (
	"fmt"

	"github.com/BurntSushi/toml"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
)

const (
	// MaxBytes is the largest text Decode accepts, in bytes.
	MaxBytes = 1 << 20
	// MaxDepth is the deepest key Decode accepts: the parts of the table name, of the dotted key and
	// of the keys of the open inline tables, added up. Arrays do not count.
	MaxDepth = 32
	// maxArrays is the number of arrays that may be open inside each other, the limit the library's
	// next release brings. Without it, 1 MiB of `[` takes 1 GB of memory.
	maxArrays = 128
	// maxCost is the most memory, in bytes by the estimate of scanner.charge, that the key names of a
	// text may cost. With the scalars of the largest text (up to 135 bytes for each of its bytes) one
	// decode stays under 200 MiB; the measurements are at TestCostCoversAllocation.
	maxCost = 64 << 20
)

// DepthError is a key deeper than Limit parts or, with Arrays set, a value with more than Limit
// arrays inside each other.
type DepthError struct {
	Line, Limit int
	Arrays      bool
}

func (e *DepthError) Error() string {
	if e.Arrays {
		return fmt.Sprintf("line %d: arrays nested deeper than %d levels; flatten the value", e.Line, e.Limit)
	}
	return fmt.Sprintf("line %d: keys nested deeper than %d levels; shorten the dotted key", e.Line, e.Limit)
}

// Kind is errkind.Refused.
func (e *DepthError) Kind() errkind.Kind { return errkind.Refused }

// SizeError is a text of Size bytes, more than Limit.
type SizeError struct{ Size, Limit int }

func (e *SizeError) Error() string {
	return fmt.Sprintf("the text has %d bytes, more than the limit of %d; split the file", e.Size, e.Limit)
}

// Kind is errkind.TooLarge.
func (e *SizeError) Kind() errkind.Kind { return errkind.TooLarge }

// CostError is a text whose key names are too long or too deep for the number of keys, tables and
// arrays below them. Line is where the limit was passed.
type CostError struct{ Line int }

func (e *CostError) Error() string {
	return fmt.Sprintf("line %d: too many keys, tables and arrays below long or deep key names; shorten the names or split the file", e.Line)
}

// Kind is errkind.Refused.
func (e *CostError) Kind() errkind.Kind { return errkind.Refused }

// Decode decodes text into v as toml.Decode does and returns its error unchanged. A text over the
// limits is refused before it is decoded, with a *SizeError, *DepthError or *CostError.
func Decode(text string, v any) (toml.MetaData, error) {
	if len(text) > MaxBytes {
		return toml.MetaData{}, &SizeError{Size: len(text), Limit: MaxBytes}
	}
	if _, err := scan(text, limits{depth: MaxDepth, arrays: maxArrays, cost: maxCost}); err != nil {
		return toml.MetaData{}, err
	}
	return toml.Decode(text, v)
}
