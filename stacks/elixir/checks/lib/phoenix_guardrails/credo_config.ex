defmodule PhoenixGuardrails.CredoConfig do
  @moduledoc """
  Reads the guardrail checks and their scopes from a Credo config file, for tests that
  run the checks on chosen files with zero tolerance (generated code, the reference
  modules a project tells agents to copy).

      checks = PhoenixGuardrails.CredoConfig.checks("config/.credo.exs")

      for {check, params} <- checks, PhoenixGuardrails.CredoConfig.in_scope?(file, params[:files]) do
        source
        |> to_source_file("reference/" <> file)
        |> run_check(check, Keyword.delete(params, :files))
        |> refute_issues()
      end

  A file name outside the baseline (`"reference/" <> file`) keeps the per-file
  baseline from applying.
  """

  @doc "The `checks.extra` list of the first config in `path`."
  @spec checks(Path.t()) :: [{module(), keyword()}]
  def checks(path \\ "config/.credo.exs") do
    path
    |> Code.eval_file()
    |> elem(0)
    |> Map.fetch!(:configs)
    |> hd()
    |> get_in([:checks, :extra])
  end

  @doc "True when `path` is in a check's `files:` scope (prefixes and regexes)."
  @spec in_scope?(Path.t(), map() | nil) :: boolean()
  def in_scope?(_path, nil), do: true

  def in_scope?(path, files) do
    Enum.any?(Map.get(files, :included, [""]), &matches?(path, &1)) and
      not Enum.any?(Map.get(files, :excluded, []), &matches?(path, &1))
  end

  defp matches?(path, %Regex{} = regex), do: Regex.match?(regex, path)
  defp matches?(path, prefix), do: String.starts_with?(path, prefix)
end
