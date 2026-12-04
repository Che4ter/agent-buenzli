defmodule PhoenixGuardrails.MixProject do
  use Mix.Project

  @version "0.3.3"

  def project do
    [
      app: :phoenix_guardrails,
      version: @version,
      elixir: "~> 1.18",
      start_permanent: false,
      deps: deps(),
      description:
        "Credo checks, mix tasks and test helpers that keep a Phoenix LiveView codebase " <>
          "inside its data-flow, error-handling and security rules."
    ]
  end

  def application do
    [extra_applications: [:logger]]
  end

  defp deps do
    [
      {:credo, "~> 1.7"},
      # LiveAssert reads LiveView streams; QueryBudget listens to repo telemetry. A
      # Phoenix project has both; the package itself only needs them for those helpers.
      {:phoenix_live_view, "~> 1.0", optional: true},
      {:telemetry, "~> 1.0", optional: true}
    ]
  end
end
