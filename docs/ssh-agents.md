# Share a read-only SSH terminal with an AI agent

Use Unison in sx when you want a local coding agent such as Claude Code or
Codex to explain terminal output while you run the commands. The agent can
read the shared pane's screen and scrollback through a local HTTP link.
The link has no operation for typing into the shell.

## Share just one pane

1. Open a fresh SSH pane in [sx](index.md#install). Check the screen and
   history for sensitive information before sharing.
2. Press Ctrl+B then uppercase `A`. Choose the pane. Sharing the entire tab
   would also include panes added later.
3. Press Enter to copy the instructions. Give them only to a trusted agent
   that can reach the local loopback address. Anyone with the link can read
   the shared output.
4. Run `uptime` yourself. The tab bar briefly shows `◉ AI reading` when the
   agent fetches data.

For example, give the agent this request along with the copied instructions.

> Read the shared screen and explain the three load averages. Tell me what
> additional information you would need to judge whether the host is busy.
> Suggest one check and wait for me to run it.

## Pause or revoke access

Press Ctrl+B then `A` and pause **before** displaying sensitive output.
Check for `◉ AI paused`. Changes made while paused stay hidden from the
reader after resuming. Pausing cannot retract information already read.

Stop the share in the same menu when done. Detaching or reconnecting a pane
keeps sharing active. After stopping, the old link returns 404 or the local
listener closes. See the [Unison API and status codes](tui.md#unison-you-type-the-agent-watches).

## Check the agent's other permissions

Unison limits only the link. A process with access to SSH keys, an SSH
agent socket or the vault master password may still connect independently.
For observation only, isolate the agent from those credentials. Tenants
organize hosts and provide no access control. For authorized execution,
see [SSH in scripts](ssh-scripts.md).
