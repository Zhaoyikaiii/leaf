# Wuwei

[简体中文](README.zh-CN.md) · [Reference](docs/reference.md)

Wuwei opens any Markdown folder or Obsidian vault on an infinite canvas. Read linked notes side by side and edit them in place.

**100% local Markdown, zero lock-in.** Your notes stay in their original folder, ready to open in Obsidian or any text editor. Wuwei keeps the search index outside the vault and can always rebuild it from your files.

## Quick Start

Install and launch the latest desktop app in a single command (no Go, Node.js or Rust required):

**macOS (Homebrew, Apple silicon)**

```sh
brew install --cask Zhaoyikaiii/wuwei/wuwei && open -a Wuwei
```

**Windows (PowerShell, x64)**

```powershell
irm https://raw.githubusercontent.com/Zhaoyikaiii/wuwei/main/scripts/install.ps1 | iex
```

**Linux (x64) / macOS without Homebrew (Shell)**

```sh
curl -fsSL https://raw.githubusercontent.com/Zhaoyikaiii/wuwei/main/scripts/install.sh | sh
```

You can also download archives manually from [GitHub Releases](https://github.com/Zhaoyikaiii/wuwei/releases).

Once Wuwei opens:

1. **Choose a vault** on the welcome screen. Select **Open a Markdown or Obsidian folder…**, create a **New vault** from one of four templates, or choose **Try the CS329Z demo**.
2. **Connect your AI client (optional).** Open **Settings → MCP**, select your client and click **One-click setup**. If the button is missing, [copy the setup command or configuration](docs/reference.md#mcp).

In the demo, choose **Quick views → 待开始讲次** (lectures to start). Open **Agent Architecture** and **History of Agents**, then press `⌥T` on macOS or `Alt+T` on Windows or Linux to tile them side by side—or click **Set as tab reading area** on a card to open notes as switchable tabs.

![The CS329Z course outline and an illustrated lecture tiled side by side on Wuwei’s dark canvas](docs/images/wuwei-canvas-dark.jpg)

## Working with your notes

- **Infinite canvas and tabs.** Follow links and backlinks to tile notes side by side. Choose **Set as tab reading area** on any note card, such as the one to the right of your outline. New notes open as tabs in that card. Switch tabs at the top or [detach one](docs/reference.md#tabbed-reading-container) to read it separately.
- **Four starter vaults.** Choose [Personal notes](examples/Personal/README.md), [Projects and tasks](examples/Workspace/README.md), [Research and experiments](examples/research) or [CS329Z course](examples/CS329Z/README.md). Existing folders need no setup.
- **Shared views and schema rules.** In search, choose **[Save as shared view](docs/reference.md#save-and-share-a-view)** to save filters in `.wuwei/views.yaml` without editing YAML. AI clients can run the same query and validate edits against `schema.yaml` through MCP.
- **Advanced workbench mode.** The default view focuses on reading, writing, search and MCP. Enable this mode in **Settings → Appearance** to show the Workflow Designer, Herdr terminals and remote machine controls.
- **One-click AI setup (MCP).** Register the current vault with Claude Code, Codex, Cursor or Claude Desktop from **Settings → MCP**. Wuwei automatically backs up existing client configurations. [Command-line setup](docs/reference.md#mcp) is also available.

![Quick views and the schema properties for lecture progress, mastery and review in light mode](docs/images/wuwei-schema-light.jpg)

## Build from Source & Development

Install the Go version in [go.mod](go.mod), Node.js 24, Rust and [just](https://github.com/casey/just). From the repository root, run the following commands to start the demo in the [web viewer](http://127.0.0.1:5173/).

```sh
just setup
just web examples/CS329Z
```

Run `just fmt` to format Go code, `just lint` for static checks and `just test` for tests. See the [desktop build instructions](docs/reference.md#build-the-desktop-app) for native development.
