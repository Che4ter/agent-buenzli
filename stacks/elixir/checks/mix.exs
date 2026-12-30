defmodule Buenzli.MixProject do
  use Mix.Project

  @version "0.13.0"

  def project do
    [
      app: :buenzli_elixir,
      version: @version,
      elixir: "~> 1.20",
      start_permanent: false,
      deps: deps(),
      description:
        "Credo checks, mix tasks and test helpers that keep a Phoenix LiveView codebase " <>
          "inside its data-flow, error-handling and security rules."
    ]
  end

  def application do
    [extra_applications: [:logger, :crypto, :inets, :ssl, :public_key]]
  end

  defp deps do
    [
      # 1.7.14 and 1.7.15 do not compile this package.
      {:credo, "~> 1.7 and >= 1.7.16"},
      # LiveAssert reads LiveView streams; QueryBudget listens to repo telemetry. A
      # Phoenix project has both; the package itself only needs them for those helpers.
      {:phoenix_live_view, "~> 1.0", optional: true},
      {:telemetry, "~> 1.0", optional: true}
    ]
  end
end
