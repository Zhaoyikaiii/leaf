# Leaf for Orca

Give an Orca agent access to a Leaf Markdown vault. Agents can search notes, read task context, record evidence, and hand a task to another open agent.

## Review a task in Orca

Choose **Leaf 审批** (the checkmark) in an open workspace's right sidebar. Read the approval form and the latest evidence from its task, expand **复核全文** for the recorded output, then click **通过**. The panel records the decision and refreshes **可开始任务**. In the sample vault, approving `APR-DEMO-01` makes `DEMO-02` available to start.

The panel's trusted worker uses this CLI and the same bound vault as the agent tools. If the reviewed material changes, refresh before submitting.

## Hand a task to an open agent

Both agents need the Leaf MCP server enabled for their workspaces and access to the same bound vault. Ask the sender to list the open agents with `list_handoff_targets`. Use the intended agent's `address` and workspace when two agents share a title.

Pass that address as `orca_target` in the ordinary `create_handoff` call. Replace the example address with the one Orca returned.

```json
{
  "task_id": "DEMO-01",
  "from_agent": "codex",
  "to_agent": "reviewer",
  "orca_target": "term_REPLACE_WITH_LIVE_HANDLE",
  "next_steps": ["Review the recorded evidence against the acceptance criteria."]
}
```

Leaf checks the target, saves the handoff, then sends Orca mail of type `handoff`. The message asks the receiver to call `task_context` with the task identifier and `get_note` with the saved handoff's exact path. The receiver sees that handoff even if a newer one arrives. Terminal agents read the wake's `orca orchestration check` message. Chats normally receive the body directly.

Leaf checks local native chats against the active Orca profile's read-only tab index. This keeps idle tabs and chats held in the background available and removes closed chats. Orca must have listed the chat at least once. On a custom profile, pass the same `ORCA_USER_DATA_PATH` to Leaf. If Leaf cannot verify the local index, the list includes a warning and continues to show verified agent terminals.

A `queued` result includes Orca's `message_id` and `from` address. When a provider runs MCP tools without the chat's identity, `create_handoff` saves the note and returns `needs_sender_shell`. The sending agent runs the returned executable and arguments in its own Orca shell. This `leaf task notify-handoff` command sends the saved note as that chat and returns the receipt. Repeating a confirmed delivery for the same saved handoff and recipient returns the original local receipt.

A stale target fails before saving. If Leaf returns `unconfirmed`, inspect the recipient mailbox for the saved note before attempting recovery. A stable optional `id` lets you identify the handoff across retries. Omitting `orca_target` saves a regular Leaf handoff.

## Install

1. Build the matching [Leaf CLI](https://github.com/Zhaoyikaiii/leaf) on the machine that runs your agent with `go -C cli install ./cmd/leaf` from its checkout. Check that the `leaf` on Orca's PATH lists `--orca-handoffs` in `leaf mcp serve --help`. Live handoffs use the Orca CLI for the sender's runtime. It must support agent discovery and `orchestration send --type handoff`.
2. From your Leaf vault (the folder containing `.forest/config.toml`), run `leaf mcp bind`. Each operating system user can bind one shared vault per host.
3. With Orca 1.4.276 or later running, install this checkout from the folder containing `orca-plugin.json`.

   ```sh
   orca plugin install . --json
   ```

   Review the command and follow Orca's approval prompt. In **Settings → MCP servers**, choose which workspaces can access Leaf. Agents with access can read and update the bound vault.

4. Start a new agent session and ask it to call `vault_config`. The returned `vault_root` should be the directory you bound, including when the agent works in another repository.

To change vaults, run `leaf mcp bind` from the new vault and restart the affected sessions. If Orca reports that the command cannot be found, check that its launch environment can find the same `leaf` executable as your terminal.

## License

This plugin is distributed under the [MIT License](LICENSE).
