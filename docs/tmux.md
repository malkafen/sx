# Using tmux over SSH and running sx inside tmux

## tmux on the remote host

A tmux started on the remote host in a pane works as in a plain terminal:

- **Prefix.** sx and tmux both use `ctrl+b` by default. Prefix F12 turns on passthrough for the
  pane: every key, the prefix too, goes to the remote tmux; plain F12 gives the keys back to sx.
  Or give one of them another prefix.
- **Mouse.** With `set -g mouse on` a click picks a remote tmux pane, a drag moves its borders
  and the wheel enters its copy mode; Alt+drag still selects text in sx.
- **Clipboard.** With `set -g set-clipboard on` a copy in the remote tmux (and an OSC 52 yank in
  vim or neovim) reaches the local clipboard (`osc52: false` in `config.yaml` turns it off).
- **Focus.** With `set -g focus-events on` programs in the remote tmux see the focus change
  when another pane or tab of sx, or another window, takes it.

```
# ~/.tmux.conf on the remote host
set -g mouse on
set -g set-clipboard on
set -g focus-events on
```

`make it` checks this against tmux 3.5a, 3.7c and 3.8.

## sx inside tmux

Inside tmux with the same prefix (tmux's `prefix` or `prefix2`) tmux takes the key first, so sx
is reached with tmux's prefix and `b`: `ctrl+b b` then the command, e.g. `ctrl+b b %`. sx sees
it runs in tmux and binds `b` to `send-prefix` in tmux's prefix table when `b` is free there;
when `b` is taken it falls back to the prefix twice (tmux's default `ctrl+b ctrl+b`). The help
(prefix `?`) and the messages show the right keys (`^B b`). Or give sx another prefix.
