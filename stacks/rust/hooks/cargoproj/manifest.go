package cargoproj

import (
	"errors"
	"fmt"

	"github.com/BurntSushi/toml"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/tomlfile"
)

// maxManifest is the largest Cargo.toml that is read.
const maxManifest = 1 << 20

// defaultEdition is the edition of a package that names none.
const defaultEdition = "2015"

// ErrNoPackage is the error for a file that belongs to no Cargo package.
var ErrNoPackage = errors.New("no Cargo package above the file")

// Edition is the Rust edition a manifest states for its package.
type Edition struct {
	Value     string // "" when Inherited
	Inherited bool   // edition.workspace = true: the workspace states it
}

// ReadEdition reads the edition of the package of the manifest at path; a package that names none
// has edition 2015. A manifest without [package] is ErrNoPackage; one that cannot be read, is over
// 1 MiB or does not parse is another error.
func ReadEdition(manifest string) (Edition, error) {
	m, err := readManifest(manifest)
	if err != nil {
		return Edition{}, err
	}
	pkg := packageTable(m)
	if pkg == nil {
		return Edition{}, ErrNoPackage
	}
	switch v := pkg["edition"].(type) {
	case nil:
		return Edition{Value: defaultEdition}, nil
	case string:
		return Edition{Value: v}, nil
	case map[string]any:
		if inherited, _ := v["workspace"].(bool); inherited {
			return Edition{Inherited: true}, nil
		}
	}
	return Edition{}, errors.New("read edition: neither a string nor inherited from the workspace")
}

// packageTable is the [package] table of a decoded manifest, else its [project] table (the old
// name, which cargo reads before edition 2024); nil when it has neither.
func packageTable(m map[string]any) map[string]any {
	if pkg, ok := m["package"].(map[string]any); ok {
		return pkg
	}
	pkg, _ := m["project"].(map[string]any)
	return pkg
}

// readManifest is the decoded Cargo.toml at path.
func readManifest(path string) (map[string]any, error) {
	data, err := fileio.Read(path, maxManifest)
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	m, err := DecodeTOML(data)
	if err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	return m, nil
}

// DecodeTOML is the decoded TOML text data of a project's file. A text that costs the library too
// much is refused with the error of tomlfile.Decode. No error quotes the text, so each may stand
// in a log: of a text that is not TOML it names the line.
func DecodeTOML(data []byte) (map[string]any, error) {
	var m map[string]any
	_, err := tomlfile.Decode(string(data), &m)
	var (
		depth *tomlfile.DepthError
		size  *tomlfile.SizeError
		cost  *tomlfile.CostError
		parse toml.ParseError
	)
	switch {
	case err == nil:
		return m, nil
	case errors.As(err, &depth), errors.As(err, &size), errors.As(err, &cost):
		return nil, err
	case errors.As(err, &parse):
		return nil, fmt.Errorf("not TOML at line %d", parse.Position.Line)
	}
	return nil, errors.New("not TOML")
}
