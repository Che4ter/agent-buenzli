package cargoproj

// RustFiles is the Git pathspec of the .rs files at any depth.
const RustFiles = ":(glob)**/*.rs"

// Named is the Git pathspec of the files with the name in any folder.
func Named(name string) string { return ":(glob)**/" + name }
