// Package mixrefresh is the Elixir part of `buenzli refresh`: it moves the :buenzli_elixir pin of a
// Mix project and has Mix write mix.lock and the rules, all in the temporary worktree. A project whose
// files it does not understand in full is a *refresh.Refused; nothing is guessed.
package mixrefresh
