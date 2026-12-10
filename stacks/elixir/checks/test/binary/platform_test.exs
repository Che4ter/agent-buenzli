defmodule Buenzli.Binary.PlatformTest do
  use ExUnit.Case, async: true

  alias Buenzli.Binary.Platform

  test "linux x86_64" do
    assert {:ok, "buenzli-linux-amd64"} =
             Platform.asset_name({:unix, :linux}, "x86_64-pc-linux-gnu", %{})
  end

  test "linux aarch64" do
    assert {:ok, "buenzli-linux-arm64"} =
             Platform.asset_name({:unix, :linux}, "aarch64-unknown-linux-gnu", %{})
  end

  test "darwin arm64" do
    assert {:ok, "buenzli-darwin-arm64"} =
             Platform.asset_name({:unix, :darwin}, "aarch64-apple-darwin24.0.0", %{})
  end

  test "windows amd64 from PROCESSOR_ARCHITECTURE, case-insensitive" do
    env = %{"PROCESSOR_ARCHITECTURE" => "AMD64"}
    assert {:ok, "buenzli-windows-amd64.exe"} = Platform.asset_name({:win32, :nt}, "win32", env)

    assert {:ok, "buenzli-windows-arm64.exe"} =
             Platform.asset_name({:win32, :nt}, "win32", %{"PROCESSOR_ARCHITECTURE" => "arm64"})
  end

  test "windows: PROCESSOR_ARCHITEW6432 wins over a 32-bit PROCESSOR_ARCHITECTURE" do
    env = %{"PROCESSOR_ARCHITECTURE" => "x86", "PROCESSOR_ARCHITEW6432" => "ARM64"}
    assert {:ok, "buenzli-windows-arm64.exe"} = Platform.asset_name({:win32, :nt}, "win32", env)
  end

  test "windows without either variable is refused" do
    assert {:error, "no buenzli binary for windows/unknown"} =
             Platform.asset_name({:win32, :nt}, "win32", %{})
  end

  test "freebsd is refused" do
    assert {:error, "no buenzli binary for freebsd/amd64"} =
             Platform.asset_name({:unix, :freebsd}, "x86_64-unknown-freebsd14.0", %{})
  end

  test "riscv64 is refused" do
    assert {:error, "no buenzli binary for linux/riscv64"} =
             Platform.asset_name({:unix, :linux}, "riscv64-unknown-linux-gnu", %{})
  end

  test "windows: an empty PROCESSOR_ARCHITEW6432 falls back to PROCESSOR_ARCHITECTURE" do
    env = %{"PROCESSOR_ARCHITECTURE" => "ARM64", "PROCESSOR_ARCHITEW6432" => ""}
    assert {:ok, "buenzli-windows-arm64.exe"} = Platform.asset_name({:win32, :nt}, "win32", env)
  end

  test "asset_name/0 names this machine's asset" do
    {os, ext} =
      case :os.type() do
        {:unix, :linux} -> {"linux", ""}
        {:unix, :darwin} -> {"darwin", ""}
        {:win32, _} -> {"windows", ".exe"}
      end

    raw =
      case os do
        "windows" ->
          Enum.find(
            [System.get_env("PROCESSOR_ARCHITEW6432"), System.get_env("PROCESSOR_ARCHITECTURE")],
            &(&1 not in [nil, ""])
          )

        _ ->
          List.to_string(:erlang.system_info(:system_architecture))
      end

    arch =
      case raw |> String.downcase() |> String.split("-") |> hd() do
        a when a in ["x86_64", "amd64"] -> "amd64"
        a when a in ["aarch64", "arm64"] -> "arm64"
        _ -> flunk("the test does not know the host architecture: #{inspect(raw)}")
      end

    assert {:ok, "buenzli-#{os}-#{arch}#{ext}"} == Platform.asset_name()
  end
end
