defmodule PhoenixGuardrails.Package.PhxNewFixtureTest do
  # Generated code that is idiomatic must pass the checks without a marker. The fixture
  # is a reduced module in the shape of the `core_components.ex` of `mix phx.new` 1.8, written for this test (input/1 with
  # its error list, table/1 with the action slot and stream container, list/1).
  use Credo.Test.Case, async: true

  alias PhoenixGuardrails.Credo.ForBlockWithoutKey
  alias PhoenixGuardrails.Credo.ForWithoutKey

  @fixture Path.expand("../fixtures/phx_new_core_components.ex.txt", __DIR__)

  for check <- [ForWithoutKey, ForBlockWithoutKey] do
    test "#{inspect(check)} reports nothing on the generated core_components" do
      @fixture
      |> File.read!()
      |> to_source_file("lib/sample_web/components/core_components.ex")
      |> run_check(unquote(check))
      |> refute_issues()
    end
  end

  test "the fixture still exercises the shapes it is for" do
    source = File.read!(@fixture)
    assert source =~ "<.error :for={msg <- @errors}>"
    assert source =~ "<%= for action <- @action do %>"
    assert source =~ "<tr :for={row <- @rows} id="
    assert source =~ "<li :for={entry <- @entry}"
  end
end
