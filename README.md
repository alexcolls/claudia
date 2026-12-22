# Claudia

A self-hosted control plane for a farm of coding agents. It runs Claude Code, Codex and Antigravity CLI in containers on one Docker server, and you control them from a phone or laptop.

- **Chat and terminal:** talk to any agent through a live feed, or open a shell in its container.
- **Task queue:** queue work with dependencies. Idle agents pick it up, and each task ends as a pushed git branch.
- **Approvals:** agents can wait for you to tap Allow or Deny, with a webhook alert to your phone.
- **Cost and performance:** spend by day, model, agent and provider, with budgets that stop work.

One owner per deployment. Claudia is an independent project, not made or endorsed by Anthropic, OpenAI or Google.

## Quick start

You need a server with Docker. On Linux, macOS or Windows (from Git Bash or WSL), run:

```bash
curl -fsSL https://raw.githubusercontent.com/alexcolls/claudia/main/install.sh | sh
```

The installer downloads the newest release to `~/.claudia`, generates a password and shows it once, then builds and starts Claudia with Compose. To pass options, add them after `sh -s --`, for example `sh -s -- --domain farm.example.com`. It takes `--dir`, `--port`, `--domain`, `--version` and, on Linux, `--install-docker`.

Or run it from a clone, which tracks `main` rather than a release:

```bash
git clone https://github.com/alexcolls/claudia && cd claudia
CLAUDIA_PASSWORD='choose-a-long-password' docker compose up -d --build
```

Claudia listens on `127.0.0.1:8080`. Keep that private and reach it through one of these:

- **Tailscale or an SSH tunnel:** nothing else to set up.
- **Your own reverse proxy:** terminate TLS there.
- **Built-in HTTPS:** point a domain at the server, open ports 80 and 443, and pass `--domain` to the installer. From a clone, run:
  ```bash
  CLAUDIA_DOMAIN=farm.example.com CLAUDIA_PASSWORD='...' \
    docker compose -f compose.yaml -f compose.https.yaml up -d --build
  ```

Then, in the web UI:

1. In **Settings**, add a credential.
2. In **Agents**, create an agent and send it a message.
3. In **Settings**, set a daily budget and a webhook URL.

## Do these before running real work

These are limits of the design, so please take them seriously.

**Use dedicated API keys with a spend limit at the provider.** Agents run code and read untrusted content, and a prompt-injected agent can read any key in its container and send it out. A key stays usable until you revoke it. Claudia's budgets are estimates, so the provider's limit is your real backstop.

**Use a fine-grained git token for one repository, and turn on branch protection for `main`.** The git token is only present while Claudia runs git, never in the agent's environment. That stops casual leaks but isn't a hard boundary, because an agent can plant git config that runs during a push. Claudia never merges, but only branch protection actually enforces that.

**On a cloud VM, block the metadata address** so agents can't take the VM's instance credentials:

```bash
sudo iptables -I DOCKER-USER -s 10.77.0.0/24 -d 169.254.169.254 -j DROP
```

Make the rule persistent using your distribution's tooling (for example `iptables-persistent`).

**Protect the UI.** The control plane holds the Docker socket, so anyone who gets into the UI effectively has root on the server. Use a long password and keep the port private.

Agents have open internet access. For untrusted repositories or sensitive data, use a separate server.

## Providers and permissions

| CLI | Providers | Permission modes |
|---|---|---|
| Claude Code | Anthropic API, Amazon Bedrock, Google Cloud, Microsoft Foundry, Anthropic-format gateway | Ask first, reviewed (not on gateways), allowlist, full auto |
| Codex | OpenAI API | Full auto |
| Antigravity (experimental) | Gemini API key, Application Default Credentials | Reviewed, allowlist, full auto |

- **Non-Claude models through a gateway:** this works, but Anthropic doesn't support running Claude Code that way, so tool use and cost figures can break.
- **Codex:** full auto only. Its own sandbox keeps the network off and may not work in a container, and OpenAI's docs advise `danger-full-access` inside Docker, so the container is the boundary.
- **Claude subscription:** create an agent with no credential, then tap **Sign in** in its Terminal tab and finish on Anthropic's page. Each agent keeps its own login in its own volume, so add one agent per account, and the agent list shows which account each one uses. Use only your own accounts. Claudia keeps no copy of the login, and because Anthropic's terms bar collecting Claude.ai tokens, it refuses to store them. Plan limits assume ordinary individual use, so these agents stay out of the queue by default, and their usage is shown in tokens rather than USD. When a plan's limit is reached, the agent pauses until you tap Resume, and any task it was running goes back in the queue.
- **Antigravity:** API key or Application Default Credentials only. Google's FAQ says wrapping `agy` isn't supported on consumer plans, and it doesn't clearly settle use inside another tool with an API key, so check that this fits your use.

If you offer this to other people rather than running it for yourself, Anthropic's [terms](https://code.claude.com/docs/en/legal-and-compliance) add conditions: each user must bring their own credentials, and you can't resell their usage.

## How it behaves

- **Cost figures are estimates.** Claude Code's figure is computed on the client, and other CLIs are priced as tokens times the table in Settings. Prices go stale, so check the dates shown there. Runs flagged `estimated` were interrupted before reporting a result, and subagent spend can't be recovered for those. `unpriced` means there's no price for that model, and Claudia refuses such agents while a USD budget is active.
- **Budgets can overshoot.** A cap is checked as usage arrives. Claude Code and Antigravity report as they go, but Codex reports only at the end of a turn, so its real ceiling is the run's time limit.
- **Restarting the control plane interrupts running agents.** Runs are marked `interrupted`, those containers restart, and pending approvals expire. Tasks then resume from the CLI's saved session.
- **Repo config doesn't run.** Claude Code gets `--setting-sources user --strict-mcp-config`, so a repo's hooks, MCP servers and skills don't load. Otherwise one agent's branch could run code in the next agent's turn. CLAUDE.md doesn't load either, so task prompts tell the agent to read it.
- **Approvals:** Claude Code only, because the other CLIs have no way to ask a person when running headless. A request waits up to 23 hours, then it's denied. Time spent waiting doesn't count against the run's time limit.

## Backups and upgrades

- **Upgrade** by running the installer again, which keeps your password and settings. In a clone, run `git pull`, then `docker compose up -d --build`.
- **Back up** the `claudia-data` volume. It holds the database and `master.key`, which decrypts your credentials. Keep the two apart if your backups leave the server.
- **Agents' files** live in volumes named `claudia-agent-<id>`. Deleting an agent deletes its volume.
- **CLI versions** are pinned in `Dockerfile.agent`. Change them there and run `docker compose up -d --build`. Agent containers are recreated on their next run, and their home volumes are kept.

## Configuration

Set these in `.env`, next to `compose.yaml`. The installer writes that file for you.

| Variable | Default | Purpose |
|---|---|---|
| `CLAUDIA_PASSWORD` | generated and logged once | Sets the login password at startup |
| `CLAUDIA_DOMAIN` | | Enables built-in HTTPS, with `compose.https.yaml` |
| `CLAUDIA_BIND`, `CLAUDIA_PORT` | `127.0.0.1`, `8080` | Where plain HTTP is published |
| `CLAUDIA_PUBLIC_URL` | | Base URL for links in alerts |
| `CLAUDIA_AGENT_MEMORY`, `CLAUDIA_AGENT_CPUS` | `4g`, `2` | Limits per agent container |

## Development

You need Go, and for linting [golangci-lint](https://golangci-lint.run), Node and ShellCheck.

```bash
make build    # the claudia binary
make test     # parsers against recorded CLI streams, cost, queue, approvals, auth, installer
make lint     # Go, JavaScript and shell
make e2e      # the whole stack in Docker, with no keys and no spend
```

`make e2e` starts a throwaway stack beside any deployment you have, and removes it afterwards. `test/fakemodel` stands in for the model APIs and a git server, so the real CLIs run for free.

| Path | What's there |
|---|---|
| `cmd/claudia` | Entry point: reads the configuration and connects the rest |
| `internal/adapter` | Everything specific to one CLI: its command line and how to read its output |
| `internal/cost` | Prices, and what a run cost |
| `internal/store` | The database, and encryption for credentials |
| `internal/docker` | The docker CLI and the agents' containers |
| `internal/farm` | Runs, the task queue, budgets, approvals and alerts |
| `internal/server` | The HTTP API, login, live feed, terminal and approval endpoint |
| `web` | The browser UI: plain JavaScript modules, with no build step |
| `test` | End-to-end checks, the installer's checks and the fake model |

`server` uses `farm`, which uses `docker` and `store`, which builds on `cost` and `adapter`. Nothing depends the other way.

To support another CLI, add an adapter to `internal/adapter` with a recorded stream in its `testdata`, a provider to `internal/store/credentials.go`, the CLI's name to `web/js/format.js`, and the CLI itself to `Dockerfile.agent`.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). To report a vulnerability, see [SECURITY.md](SECURITY.md).

## License

MIT
