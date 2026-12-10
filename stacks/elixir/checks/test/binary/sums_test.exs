defmodule Buenzli.Binary.SumsTest do
  use ExUnit.Case, async: true

  alias Buenzli.Binary.Sums

  @cases Path.expand("../../../../../scripts/test/fixtures/sha256sums/cases.json", __DIR__)
         |> File.read!()
         |> JSON.decode!()

  test "the case table is loaded" do
    assert length(@cases) > 20
  end

  for %{"name" => name, "text" => text, "expect" => expect} = c <- @cases do
    @text text
    @expect expect
    @entries Map.get(c, "entries")

    test "case: #{name}" do
      case @expect do
        "ok" ->
          assert {:ok, @entries} = Sums.parse(@text)

        %{"error" => reason} ->
          assert {:error, {:file, ^reason}} = Sums.parse(@text)

        %{"error_line" => line} ->
          assert {:error, {^line, reason}} = Sums.parse(@text)
          assert is_binary(reason)
      end
    end
  end

  test "bytes that are not UTF-8 are refused" do
    assert {:error, {1, "not UTF-8"}} = Sums.parse(<<0xFF, 0xFE>>)
  end
end
