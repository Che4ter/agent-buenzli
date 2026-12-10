defmodule Buenzli.Binary.Platform do
  @moduledoc """
  Maps the host to the name of its release asset: `buenzli-<os>-<arch>[.exe]`.

  Linux and macOS take the architecture from the prefix of `system_architecture`
  (`x86_64`/`amd64`, `aarch64`/`arm64`). On Windows that string is no use, so the architecture
  comes from `PROCESSOR_ARCHITEW6432` (set for a 32-bit process on a 64-bit host, and by Git
  Bash on `windows-11-arm`), else `PROCESSOR_ARCHITECTURE`. Nothing here makes an atom from
  data (UNSAFE-06).
  """

  @type env :: %{String.t() => String.t()}

  @doc "The asset name for this machine."
  @spec asset_name() :: {:ok, String.t()} | {:error, String.t()}
  def asset_name do
    asset_name(
      :os.type(),
      List.to_string(:erlang.system_info(:system_architecture)),
      System.get_env()
    )
  end

  @doc "The asset name for the given OS type, system architecture string and environment."
  @spec asset_name({atom(), atom()}, String.t(), env()) ::
          {:ok, String.t()} | {:error, String.t()}
  def asset_name(os_type, system_arch, env) do
    {os, arch} = host(os_type, system_arch, env)

    case {os, arch} do
      {os, arch} when os in ["linux", "darwin"] and arch in ["amd64", "arm64"] ->
        {:ok, "buenzli-#{os}-#{arch}"}

      {"windows", arch} when arch in ["amd64", "arm64"] ->
        {:ok, "buenzli-windows-#{arch}.exe"}

      {os, arch} ->
        {:error, "no buenzli binary for #{os}/#{arch}"}
    end
  end

  defp host({:win32, _}, _system_arch, env) do
    raw = non_empty(env["PROCESSOR_ARCHITEW6432"]) || non_empty(env["PROCESSOR_ARCHITECTURE"])
    {"windows", if(raw, do: arch(raw), else: "unknown")}
  end

  defp host({:unix, :linux}, system_arch, _env), do: {"linux", arch(system_arch)}
  defp host({:unix, :darwin}, system_arch, _env), do: {"darwin", arch(system_arch)}
  defp host({family, name}, system_arch, _env), do: {os_label(family, name), arch(system_arch)}

  defp os_label(:unix, name), do: Atom.to_string(name)
  defp os_label(family, _name), do: Atom.to_string(family)

  defp non_empty(value) when is_binary(value) and value != "", do: value
  defp non_empty(_value), do: nil

  defp arch(raw) do
    prefix = raw |> String.downcase() |> String.split("-", parts: 2) |> hd()

    case prefix do
      p when p in ["x86_64", "amd64"] -> "amd64"
      p when p in ["aarch64", "arm64"] -> "arm64"
      other -> other
    end
  end
end
