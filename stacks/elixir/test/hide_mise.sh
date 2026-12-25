# Sourced by the Elixir stack's suites that must run without Mise.
# hide_mise <folder>: takes `mise` off the PATH and keeps everything else. A PATH folder that holds it
# (/usr/bin, Homebrew's bin) holds other tools too, so a folder of links below <folder> to all but
# `mise` takes its place; Mise's shims folder is dropped. 1, with the PATH as before, when the links
# cannot be made.
hide_mise() {
  hide_plain=
  hide_n=0
  hide_ifs=$IFS; IFS=:
  for hide_dir in $PATH; do
    case "$hide_dir" in */mise/shims) continue ;; esac
    if [ -x "$hide_dir/mise" ]; then
      hide_n=$((hide_n + 1))
      hide_links="$1/$hide_n"
      { mkdir -p "$hide_links" && ln -s "$hide_dir"/* "$hide_links" && rm "$hide_links/mise"; } ||
        { IFS=$hide_ifs; return 1; }
      hide_dir=$hide_links
    fi
    hide_plain=${hide_plain:+$hide_plain:}$hide_dir
  done
  IFS=$hide_ifs
  PATH=$hide_plain
  export PATH
}
