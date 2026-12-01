defmodule PhoenixGuardrails.OwnRescuesTest do
  use ExUnit.Case, async: true

  alias PhoenixGuardrails.Credo.CatchAllRescue

  @lib Path.expand("../../lib", __DIR__)

  test "the package's own lib/ has no unmarked bare rescue" do
    issues =
      for file <- Path.wildcard(Path.join(@lib, "**/*.ex")),
          source = Credo.SourceFile.parse(File.read!(file), file),
          issue <- CatchAllRescue.run(source, []),
          do: "#{Path.relative_to(file, @lib)}:#{issue.line_no}"

    assert issues == []
  end
end
