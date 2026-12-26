# Share a read-only SSH terminal with an AI agent

Use Unison in sx to let a local agent such as Claude Code, Codex or OpenCode
explain terminal output while you run the commands. The agent can read the
shared pane's screen and scrollback through a local HTTP link.
The link has no operation for typing into the shell.

## Set up the optional SSH skill

The [ssh-with-sx skill](https://github.com/malkafen/sx/blob/main/skills/ssh-with-sx/SKILL.md)
helps agents choose between observing a pane, previewing targets and running
authorized commands. You can share a pane without installing the skill.

1. [Install sx](index.md#install) where the agent runs and check `sx -v`.
   The preview and comparison examples require sx 0.48.0 or newer.
2. In the project where you use the agent, run the following command with
   [the skills CLI](https://github.com/vercel-labs/skills). Select your
   agent when prompted. Add `-g` for a user-wide installation.

   ```sh
   npx skills add malkafen/sx --skill ssh-with-sx
   ```

   Without Node.js, copy the `skills/ssh-with-sx` directory from an sx
   checkout into your project's `.agents/skills/` for Codex, Cursor or
   OpenCode, or `.claude/skills/` for Claude Code.

3. Start a new session and try the request below with a saved group.
   If the agent does not select the skill, mention `ssh-with-sx` by name.

> Show me which servers in the web group would run `df -h /`.
> Preview only. Do not connect to any host.

Expect a local [route preview](cli.md) with `sx run --dry-run`.
If your version lacks that flag, update sx before trying the preview.
For observation only, follow the steps below and keep SSH credentials
out of the agent's environment.

### OpenCode

To select [OpenCode](https://opencode.ai/docs/skills/) directly, run these
commands from your project directory.

```sh
npx skills add malkafen/sx --skill ssh-with-sx -a opencode
opencode debug skill
```

Look for `ssh-with-sx` in the list. OpenCode also discovers
`.opencode/skills/ssh-with-sx/SKILL.md` if you prefer a manual install.
Use one location per project to avoid duplicate entries.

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
