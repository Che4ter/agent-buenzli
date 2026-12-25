"""stacks/elixir/test/hide_mise.sh: takes `mise` off the PATH and nothing else."""

import subprocess
from pathlib import Path

HELPER = Path(__file__).resolve().parents[2] / "stacks" / "elixir" / "test" / "hide_mise.sh"


def tool(folder: Path, name: str) -> None:
    folder.mkdir(parents=True, exist_ok=True)
    path = folder / name
    path.write_text("#!/bin/sh\n")
    path.chmod(0o755)


def run(script: str, path: str) -> list[str]:
    out = subprocess.run(
        ["/bin/sh", "-c", f'. "{HELPER}"; {script}'],
        env={"PATH": path},
        capture_output=True,
        text=True,
        check=True,
    )
    return out.stdout.split()


# prints "[a][b]" only with the field separator the shell had before
WORDS = 'words="a b"; printf "[%s]" $words; echo; '


def system_folder(tmp_path: Path) -> Path:
    """A folder that holds mise and another tool, as /usr/bin can."""
    system = tmp_path / "usr" / "bin"
    tool(system, "mise")
    tool(system, "beside")
    return system


def test_only_mise_leaves_the_path(tmp_path: Path) -> None:
    system = system_folder(tmp_path)
    plain = tmp_path / "plain"
    shims = tmp_path / "mise" / "shims"
    tool(plain, "other")
    tool(shims, "shim")
    found = run(
        f'hide_mise "{tmp_path}/links" || exit 1; {WORDS}'
        "for t in mise beside other shim; do command -v $t >/dev/null && echo $t; done; true",
        f"{shims}:{system}:{plain}:/usr/bin:/bin",  # /usr/bin: mkdir, ln and rm
    )
    assert found == ["[a][b]", "beside", "other"]


def test_the_new_path_reaches_child_processes(tmp_path: Path) -> None:
    path = f"{system_folder(tmp_path)}:/usr/bin:/bin"
    found = run(
        f'unset PATH; PATH="{path}"; hide_mise "{tmp_path}/links" || exit 1; /usr/bin/env',
        path,
    )
    (child,) = [line for line in found if line.startswith("PATH=")]
    assert child.startswith(f"PATH={tmp_path}/links/1:")


def test_links_that_cannot_be_made_are_told(tmp_path: Path) -> None:
    path = f"{system_folder(tmp_path)}:/usr/bin:/bin"
    (tmp_path / "file").write_text("")
    found = run(
        f'hide_mise "{tmp_path}/file" 2>/dev/null || echo refused; {WORDS}echo "$PATH"',
        path,
    )
    assert found == ["refused", "[a][b]", path]
