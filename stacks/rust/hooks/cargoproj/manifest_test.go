package cargoproj

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/tomlfile"
)

func TestReadEdition(t *testing.T) {
	for _, c := range []struct {
		name, text string
		want       Edition
	}{
		{"2024", packageToml + "edition = \"2024\"\n", Edition{Value: "2024"}},
		{"absent", packageToml, Edition{Value: "2015"}},
		{"inherited", packageToml + "edition.workspace = true\n", Edition{Inherited: true}},
		{"inherited, inline table", packageToml + "edition = { workspace = true }\n", Edition{Inherited: true}},
		{"the old table name", "[project]\nedition = \"2021\"\n", Edition{Value: "2021"}},
		{"package wins over project", packageToml + "edition = \"2021\"\n[project]\nedition = \"2018\"\n", Edition{Value: "2021"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			manifest := filepath.Join(build(t, map[string]string{"Cargo.toml": c.text}), "Cargo.toml")
			got, err := ReadEdition(manifest)
			if err != nil || got != c.want {
				t.Errorf("ReadEdition(%q) = %+v, %v, want %+v, nil", c.text, got, err, c.want)
			}
		})
	}
}

func TestReadEditionErrors(t *testing.T) {
	read := func(t *testing.T, text string) (Edition, error) {
		t.Helper()
		return ReadEdition(filepath.Join(build(t, map[string]string{"Cargo.toml": text}), "Cargo.toml"))
	}
	t.Run("virtual manifest", func(t *testing.T) {
		if got, err := read(t, "[workspace]\n"); !errors.Is(err, ErrNoPackage) || got != (Edition{}) {
			t.Errorf("ReadEdition(virtual) = %+v, %v, want ErrNoPackage", got, err)
		}
	})
	for _, c := range []struct{ name, text string }{
		{"broken TOML", "[package\n"},
		{"edition is a number", packageToml + "edition = 2021\n"},
		{"inherited is false", packageToml + "edition.workspace = false\n"},
		{"edition is an empty table", packageToml + "edition = {}\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := read(t, c.text)
			if err == nil || errors.Is(err, ErrNoPackage) || got != (Edition{}) {
				t.Errorf("ReadEdition(%q) = %+v, %v, want an error", c.text, got, err)
			}
		})
	}
	t.Run("at the cap", func(t *testing.T) {
		text := packageToml + "edition = \"2024\"\n"
		line := "#" + strings.Repeat("x", 62) + "\n"
		text += strings.Repeat(line, (1<<20-len(text))/len(line))
		text += strings.Repeat("\n", 1<<20-len(text))
		if got, err := read(t, text); err != nil || got != (Edition{Value: "2024"}) {
			t.Errorf("ReadEdition(1 MiB) = %+v, %v, want edition 2024", got, err)
		}
	})
	t.Run("over the cap", func(t *testing.T) {
		var tooLarge *fileio.TooLargeError
		text := packageToml + "# " + strings.Repeat("x", 1<<20) + "\n"
		if got, err := read(t, text); !errors.As(err, &tooLarge) || got != (Edition{}) {
			t.Errorf("ReadEdition(over 1 MiB) = %+v, %v, want a TooLargeError", got, err)
		}
	})
	t.Run("no file", func(t *testing.T) {
		if _, err := ReadEdition(filepath.Join(t.TempDir(), "Cargo.toml")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("ReadEdition(missing) error = %v, want fs.ErrNotExist", err)
		}
	})
}

// A manifest that costs the TOML library too much is refused, and no edition is assumed for it.
func TestReadEditionRefused(t *testing.T) {
	for _, c := range []struct {
		name, text string
		arrays     bool
	}{
		{"a key of 33 parts", strings.Repeat("a.", 32) + "a = 1\n" + packageToml, false},
		{"200 open arrays", "a = " + strings.Repeat("[", 200) + strings.Repeat("]", 200) + "\n" + packageToml, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := ReadEdition(filepath.Join(build(t, map[string]string{"Cargo.toml": c.text}), "Cargo.toml"))
			var depth *tomlfile.DepthError
			if !errors.As(err, &depth) || depth.Arrays != c.arrays || got != (Edition{}) {
				t.Errorf("ReadEdition(%s) = %+v, %v, want a DepthError with Arrays %t", c.name, got, err, c.arrays)
			}
		})
	}
}

// The error of a manifest that is not TOML may stand in a log: it names the line, not the text.
func TestReadEditionParseErrorNamesTheLine(t *testing.T) {
	text := packageToml + "secretkey = secretvalue\n"
	line := strings.Count(text, "\n")
	_, err := ReadEdition(filepath.Join(build(t, map[string]string{"Cargo.toml": text}), "Cargo.toml"))
	want := fmt.Sprintf("parse manifest: not TOML at line %d", line)
	if err == nil || err.Error() != want {
		t.Errorf("ReadEdition(broken) error = %v, want %q", err, want)
	}
}

// Every refusal of tomlfile keeps its type, so that its own words reach the log.
func TestDecodeTOMLRefusals(t *testing.T) {
	var keys strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&keys, "k%d = 1\n", i)
	}
	var (
		depth *tomlfile.DepthError
		size  *tomlfile.SizeError
		cost  *tomlfile.CostError
	)
	for _, c := range []struct {
		name, text string
		want       any
	}{
		{"deep", strings.Repeat("a.", 32) + "a = 1\n", &depth},
		{"large", strings.Repeat("\n", tomlfile.MaxBytes+1), &size},
		{"costly", "[" + strings.Repeat("t", 10000) + "]\n" + keys.String(), &cost},
	} {
		t.Run(c.name, func(t *testing.T) {
			if m, err := DecodeTOML([]byte(c.text)); m != nil || !errors.As(err, c.want) {
				t.Errorf("DecodeTOML(%s) = %d keys, %v, want no table and %T", c.name, len(m), err, c.want)
			}
		})
	}
}
