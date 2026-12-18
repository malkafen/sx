# Multiple SSH sessions in tabs and split panes

To watch two servers side by side, start `sx`, mark each saved host with Space
and press Enter. Both shells open in one tab. For separate tabs, open the first
host with Enter, press Ctrl+B then `m` to return to the list and open the next host.

## Find the right server

If the list is empty, [save a host](index.md#save-your-first-host) or
[import your SSH config](ssh-config.md). Press `/` and type part of a name,
address, group or note. Press Enter to leave the filter, then Space to mark
the selected row. With hosts marked, Enter in the list opens them together.

## Compare two live shells

Press Ctrl+B, release it, then press the key in the table. Repeat the prefix
for each action. [Inside tmux](tmux.md#sx-inside-tmux) the prefix can differ.

| Key | Action |
| --- | --- |
| `%` or `"` | Pick another host to the right or below |
| `o` | Focus the next pane |
| `z` | Zoom the current pane or return to the split |
| `n` or `p` | Move to the next or previous tab |
| `w` | Find a tab across projects |
| `[` | Enter scrollback to read earlier output |

To check the kernel version in each shell, first make sure every pane is at
a prompt. Press Ctrl+B then `a` to mark all panes. Type `uname -r` and press
Enter. Press Ctrl+B then `a` again and check that the `≡` mark is gone before
typing anything specific to one host. Zoomed panes still broadcast to hidden
marked panes. For a large group, [compare command output automatically](parallel-ssh.md).

## Return to a session

With the default settings, Ctrl+B then `d` detaches. Run `sx` again on the same
computer to reattach. If the network drops, press `r` in the disconnected pane
to start a new connection.

After a reboot, sx [restores the layout](restore.md) and logs in again.
To keep a program running on the server across SSH disconnects, start it
inside [remote tmux](tmux.md#tmux-on-the-remote-host).
