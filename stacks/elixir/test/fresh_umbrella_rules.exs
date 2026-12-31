# Run by fresh_app_test.sh in the root of a new umbrella after `mix buenzli.rules_sync`: which rule
# files the files of the project load, by `.claude/rules/glob-table.json`.
table = JSON.decode!(File.read!(".claude/rules/glob-table.json"))
reached = Map.new(table, fn {name, globs} -> {name, Enum.flat_map(globs, &Path.wildcard/1)} end)
loads = fn path -> for {name, files} <- reached, path in files, do: name end

expected = %{
  "apps/shop/lib/shop/repo.ex" => ~w(ecto.md elixir.md otp.md security.md core-writes.md core-structure.md),
  "apps/shop/lib/shop/application.ex" => ~w(otp.md choosing-the-tool.md),
  "apps/shop_web/lib/shop_web/application.ex" => ~w(otp.md choosing-the-tool.md liveview.md),
  "apps/shop_web/lib/shop_web/router.ex" => ~w(liveview.md security-web.md security-config.md),
  "apps/shop_web/test/test_helper.exs" => ~w(testing.md core-time-tests.md),
  "apps/shop_web/assets/js/app.js" => ~w(assets-js.md),
  "config/test.exs" => ~w(testing.md security-config.md elixir.md)
}

lost = for {path, names} <- expected, name <- names, name not in loads.(path), do: "#{path} does not load #{name}"
domain_only = for name <- ~w(liveview.md security-web.md), name in loads.("apps/shop/lib/shop/repo.ex"), do: "repo.ex loads #{name}"
# A new umbrella has no document, migration or LiveView yet.
later = ~w(core-spec.md review.md migrations.md writing-better-phoenix-code.md)
nowhere = for {name, []} <- reached, name not in later, do: "#{name} reaches no file"

case lost ++ domain_only ++ nowhere do
  [] -> :ok
  problems -> Enum.each(problems, &IO.puts/1) && System.halt(1)
end
