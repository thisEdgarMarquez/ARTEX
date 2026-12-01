# Claude Code subscription provider (experimental)

ARTEX can use the unmodified Claude Code CLI as a local provider with the
operator's own `claude.ai` subscription login. Claude Code owns sign-in and
credential storage; ARTEX does not read Claude credential files or tokens.

1. For a local ARTEX binary, install a current Claude Code CLI (version
   2.1.332 or newer recommended for the model picker) for the OS account that
   runs ARTEX. Docker Compose builds include the CLI only when you opt in.
2. Run `claude auth login` in a terminal and choose the Claude subscription
   account. `claude auth status` should report `loggedIn: true` and
   `authMethod: "claude.ai"`. ARTEX does not accept `api_key`, `third_party`, or
   `oauth_token` for this profile.
3. Add a `claude-code` LLM profile in ARTEX. Open **Choose model** to read the
   CLI's signed-in model suggestions, or enter a CLI alias such as `sonnet` or
   `opus` or a full model ID. Choose an effort level or leave **Model default**.
   No API key or base URL is needed. If `claude` is not on ARTEX's `PATH`, set
   `ARTEX_CLAUDE_CODE_BIN` to the executable path before starting ARTEX.
4. Put the `claude-code` and ChatGPT plan profiles in a pool in your desired
   order. ARTEX can try the next profile when the first returns a recognized
   subscription usage-limit error before emitting a reply.

For a checkout-built Docker Compose image, add `ARTEX_WITH_CLAUDE_CODE=1` to
the checkout's `.env`, then build and start `artex`:

```bash
sudo docker compose build artex
sudo docker compose up -d artex
```

The default build and published image omit the CLI. The opt-in build uses an
exact package version and npm lockfile integrity hashes for both the package
and its platform-native binary. Sign in **inside** the `artex` container:

```bash
sudo docker compose exec artex env -u ANTHROPIC_API_KEY -u ANTHROPIC_AUTH_TOKEN claude auth login
sudo docker compose exec artex env -u ANTHROPIC_API_KEY -u ANTHROPIC_AUTH_TOKEN claude auth status
```

Run these from the ARTEX checkout on the host. Omit `sudo` if your user can
access Docker directly. The LLM sign-in panel has copyable versions of both
commands.

If the container cannot open a browser, copy the login URL into a browser and
paste its displayed code into the CLI prompt. The Compose service sets
`CLAUDE_CONFIG_DIR=/root/.claude` and mounts a dedicated `claude_config` volume,
as [Anthropic recommends for containers](https://code.claude.com/docs/en/devcontainer#persist-authentication-and-settings-across-rebuilds).
That volume keeps the login across `docker compose up -d artex` and `./update.sh`.
It contains reusable credentials, so protect it and back it up separately from
ARTEX's PostgreSQL, `data/`, and `keys/` backups.

The adapter runs `claude -p` with restricted tools, no user/project/local
settings or their hooks, a neutral temporary working directory, and no CLI
session persistence. It passes ARTEX's conversation through stdin and gives
Claude Code a single real MCP server (`--mcp-config`, `--allowedTools
mcp__artex__*`) listing exactly the ARTEX tools available this turn, so the
model calls one with its own native tool-calling instead of any custom text
convention. That MCP server is the ARTEX binary itself, re-invoked through a
hidden subcommand (`__artex-mcp-bridge-serve`); it never executes a tool —
it only captures the one call the model made and ends the CLI run, handing
the request back to ARTEX, which executes it and calls the provider again
with the result, exactly as for a plain-text reply. The adapter removes
inherited API-key and third-party provider environment overrides from the
Claude child process so they cannot silently supersede the subscription login.
It passes the selected effort via the CLI's `--effort` flag. The model picker
uses the CLI's `initialize` handshake without sending a model request, as
[Hermes does](https://github.com/NousResearch/hermes-official-plugins/blob/main/claude-subscription-directsdk/directsdk_setup.py).
This is an internal CLI protocol and can change between CLI versions. If the
probe fails, ARTEX offers alias suggestions and still lets you enter a model
ID manually; **Test connection** verifies the selected model and effort.

## Multiple Claude accounts

Each `claude-code` profile can use its own claude.ai login. Add an account
under System > LLM (or `POST /api/llm/subscription-accounts`), then run the
`login_command` it shows. The config directory is derived from the account id
as `$CLAUDE_CONFIG_DIR/accounts/<id>` (default `~/.claude/accounts/<id>`), is
created with mode 0700 and is never taken from the client. Profiles without an
account keep using the default login. Deleting an account removes only its own
directory.

## Limits

- The CLI finishes each action before ARTEX receives it. ARTEX's stream events
  are therefore buffered, and there is one tool request per CLI invocation.
- Token usage is not reported for a turn that ends in a tool call: the CLI is
  terminated the moment the bridge captures the call, before it would have
  printed its own final usage summary. A plain-text turn still reports usage
  normally.
- Claude Code's own prompt/session handling may differ from ARTEX's native API
  providers. The adapter does not honor ARTEX HTTP proxy, max-token, thinking
  switch, or request-rate settings. Available effort levels depend on the
  selected Claude model.
- Subscription usage and limits are governed by Anthropic. The adapter
  recognizes explicit session, weekly, or usage-limit errors for profile
  fallback; transient rate limits remain ordinary provider errors. If paid
  extra usage credits are enabled, Claude Code may continue on those credits
  instead of returning a limit error, so fallback would not occur at the end
  of the plan's included allowance.

For CLI behavior, see Anthropic's [CLI reference](https://code.claude.com/docs/en/cli-reference),
[programmatic use](https://code.claude.com/docs/en/headless), and
[authentication terms](https://code.claude.com/docs/en/legal-and-compliance).
Anthropic describes conditions for running its unmodified binary with an end
user's own login in a product; check those terms before distributing a hosted
integration.
