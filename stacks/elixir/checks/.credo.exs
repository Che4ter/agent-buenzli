# The package's own Credo run: Credo's default config plus the check that fails the run when a
# file was not read (its stock checks and params stay as Credo ships them).
%{
  configs: [
    %{
      name: "default",
      # Credo's default of 5000 ms is passed on a loaded machine. A config/.credo.exs, read after
      # this file, would override this value.
      parse_timeout: 60_000,
      checks: %{extra: [{Buenzli.Credo.UnreadSourceFile, []}]}
    }
  ]
}
