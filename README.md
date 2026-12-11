# scimux

**Your control room for supervising AI-assisted research.**
Run many investigations without losing the plot: scimux shows you where you're
needed and keeps every discovery traceable.

*Pronounced “sigh-mux” — sci as in sci-fi, mux as in tmux.*

[![Version](https://img.shields.io/github/v/release/scimux/scimux?label=version&color=blue)](https://github.com/scimux/scimux/releases)
[![License](https://img.shields.io/badge/license-MPL--2.0-brightgreen)](LICENSE)

## Install

```sh
curl -fsSL https://scimux.ai/install | bash
scimux
```

Then open <http://127.0.0.1:8787/>, tap **+**, choose an installed agent and
start a conversation. The installer puts one static binary in
`~/.local/bin`; it uses no `sudo`, changes no shell files, and installs no
agent CLI.

You can also download a binary from the
[releases page](https://github.com/scimux/scimux/releases) or build it yourself:

Source builds require Go 1.26 or later. With Go's default
`GOTOOLCHAIN=auto`, this module selects the patched Go 1.26.12 toolchain.

```sh
env GOTOOLCHAIN=auto CGO_ENABLED=0 go build -o scimux ./cmd/scimux
```

## What it gives you

- One view of every investigation: working, quiet, finished, or waiting for
  your input.
- Conversations rendered from each agent's structured records, with a raw
  inspect view when scimux cannot make a reliable claim.
- A metro-map view of journeys, forks, page turns, and token usage (where
  supported).
- Search across live and archived chats, plus immutable bookmarks that jump
  back to their source. Images captured by new bookmarks remain available
  after the source chat is removed.
- Mutable notes with sections and embedded chat references, so conclusions
  stay attached to evidence.
- File and image attachments, auditable approval decisions, conversation
  forks, and explicit one-turn auto-approval.

Closing the browser does not stop the agents. Each chat has its own worker.
Ordinary chats and Genies created with **Save chat history** enabled write new
conversation history continuously to plain JSONL on your machine. A Genie
created with that setting disabled keeps new scimux conversation events only
in its live worker's memory; edit the Genie to see the saved choice, then
recreate it to choose differently. The setting is on by default and cannot be
changed after creation. Unsupported workers refuse the private-history launch.
A surviving worker keeps its buffer across web or muxer restarts; worker exit
loses it, and recovery never replays provider transcripts into saved history.
Provider-native records and deliberate note/file saves are outside this
setting; automatic scimux asset capture is suppressed. An older scimux binary
that ignores this setting is not a privacy guarantee.

## Supported agent harnesses

scimux supervises an agent CLI you installed and authenticated yourself. It
does not provide model access, accounts, subscriptions, credentials, or
tokens.

| Agent | scimux integration | What must be installed |
| --- | --- | --- |
| [Claude Code](https://code.claude.com/docs/en/overview) | Owned tmux session, transcript, official hooks, and Remote Control | A current `claude` release, plus `tmux`; tested with v2.1.278 |
| [Codex CLI](https://developers.openai.com/codex/cli/) | Codex app-server protocol | `codex` |
| [pi](https://pi.dev/) | Agent Client Protocol (ACP) | `pi-acp`; `pi` enables model discovery |
| [opencode](https://opencode.ai/docs) | ACP via `opencode acp` | `opencode` |
| [Grok CLI](https://docs.x.ai/build/cli/reference) | ACP via `grok agent stdio` | `grok`, authenticated with `grok login` |
| [Cursor CLI](https://docs.cursor.com/en/cli/installation) | ACP via `cursor-agent acp` | `cursor-agent` |
| [dsh](https://github.com/deepseek-ai/deepseek-harness) | ACP via `dsh --profile acp` | `dsh` and an `acp` profile whose default model is usable |
| [Mistral Vibe](https://github.com/mistralai/mistral-vibe) | ACP via `vibe-acp` | `vibe-acp`, installed and authenticated by you |
| [GitHub Copilot CLI](https://docs.github.com/en/copilot/reference/copilot-cli-reference/acp-server) | ACP via `copilot --acp --stdio --no-auto-update` | `copilot`, signed in with `copilot login`, on a Copilot plan or your own model provider |
| [Muse Code](https://developer.meta.com/ai/products/muse-code/) | MSP via `muse serve` | `muse`; launch consent is off until the computer owner enables it |

The new-activity dialog shows only harnesses that are launchable on the
current machine. Model and reasoning choices come from each CLI where it has a
read-only discovery surface. Startup and an ordinary **Check for harness
updates** detect `vibe-acp` by `PATH` and do not execute it. They offer Vibe with (default) model and
(default) thinking. Launching those defaults sends no ACP model or thinking
setter; Vibe chooses its own default. dsh has no discovery surface scimux can
use, so a dsh chat launches on the harness default.

The burger menu's **Check for harness updates** action refreshes that local
inventory and the read-only model catalogs, checks each harness's public
release channel, and checks for a new scimux release. This is the way a
long-running scimux notices a newly installed CLI, a changed pi/OpenCode
configuration, or a newly published model such as a Grok model without being
restarted. It does not install harness updates. It still cannot enumerate dsh
models. Cursor has no public version channel in this menu, so its row shows
the installed version only. For Vibe, scimux reads adjacent `mistral-vibe`
package metadata when available and compares it with the latest published
version on an explicit update check. It does not execute `vibe-acp` for either
check. Unsupported or ambiguous installations show that version metadata is
unavailable.

Under Mistral Vibe's row, an unchecked box can include one inspection of its
model and thinking menus on the next update check. The box applies to that
click and resets when the action starts or the menu closes. It appears only
when Vibe is installed and launchable. It is one-shot: scimux does not store
it as consent.
Inspection opens one temporary ACP session and reads the model and thinking
menus returned by `session/new`. It never sends a prompt or changes a model.
Protocol work has a 12-second budget after process startup. `initialize`,
which also waits for the agent to start, may take up to 8 seconds; each later
call is limited to 4 seconds and close to 2 seconds within that budget. An explicit
model or thinking choice at chat launch uses ACP setters and, with
Vibe 2.25, persists in Vibe's config. A failed, timed-out, or empty inspection
leaves Vibe launchable on (default) model and (default) thinking, with no
invented model or thinking level. When Vibe has no usable default, or its
configuration or authentication cannot create a session or answer a prompt,
scimux reports Vibe's own failure.

scimux runs GitHub Copilot CLI as `copilot --acp --stdio --no-auto-update`,
using the Copilot sign-in you already made with `copilot login`. scimux launches
it on Copilot's own default
model and default reasoning, and sends no model or effort setter unless you
choose one. The burger menu's **Check for harness updates** reads the installed
version with `copilot --version --no-auto-update`, which reports the executable
that was launched, and compares it with the latest `@github/copilot` npm
package version. It never runs `copilot update` or `copilot version`, and it
installs nothing. Under Copilot's row, an unchecked box can include one
inspection of the model menu that Copilot's ACP session advertises. The box
resets when the action starts and appears only when `copilot` is installed and
launchable. The inspection opens one temporary ACP session, sends no prompt,
switches no model, and closes that session. Closing it does not prove that
Copilot deletes the session from its own history. A failed, timed-out, or empty
inspection leaves the default launch with no invented model or effort level.
scimux names itself in `clientInfo` and states `interactive: false` in Copilot's
client metadata. The installed `copilot help acp` says that explicit value takes
precedence and describes it for automated drivers that name themselves, so
Copilot classifies scimux as non-interactive, not as a person-driven client.
Concurrent permission requests are shown one at a time in the
order Copilot raised them, up to eight waiting behind the one shown. A request
still held when its turn ends is released as cancelled.
The context gauge for a Copilot chat is Copilot's streamed occupancy. Each
turn's token total is recorded once as spend and is never shown as the gauge.

Known limitation: in direct tests against Copilot CLI 1.0.115, a turn that
used tools after an approved fetch ended with no final assistant text, while a
plain question got its reply. scimux shows only what Copilot sends, so such a
turn can end without a reply. The cause is not established.

Your Copilot account decides what applies to your prompts and outputs. GitHub's
[Terms of Service](https://docs.github.com/en/site-policy/github-terms/github-terms-of-service)
and [Privacy Statement](https://docs.github.com/en/site-policy/privacy-policies/github-privacy-statement)
govern a GitHub-hosted Copilot account. Individual plans may use prompts and
outputs for model training unless you opt out in your Copilot settings;
Business and Enterprise differ. If you run Copilot on your own model provider
(bring your own key), that provider's terms and data handling apply to those
requests. scimux cannot see which account setting or provider you use, so it
does not state either one as the provider of a chat.

scimux starts Claude Code with [`--remote-control`](https://code.claude.com/docs/en/remote-control),
so the same local session can also be continued from `claude.ai` or the Claude
mobile app when your Anthropic account permits it.

### dsh profile setup

scimux launches `dsh --profile acp`. That profile has its own model route, so
a model selected in `dsh web` is not necessarily the model its ACP profile
uses. For DeepSeek's official service, store `DEEPSEEK_API_KEY` through dsh's
Models page, or export it in the environment that launches scimux.

For a custom or local provider already declared in `~/.dsh/settings.yaml`, set
the ACP route in `~/.dsh/profiles/acp/cordis.patch.yml` to the same provider and
model identifiers; for example:

```yaml
- id: acp
  config:
    provider: mynamefortheprovider
    model: qwen/qwen3.8-27b
```

Check the effective profile before starting scimux:

```sh
dsh --profile acp --dump-config
```

## How it works

`scimux` is the only public command. The one executable runs three layers:

```text
browser <-> web child <-> muxer <-> one session worker per chat <-> agent CLI
```

The muxer owns the listener and durable metadata. The web child serves the
embedded interface. A worker owns each CLI connection and is the sole writer
of that chat's session log. Claude runs in a private tmux session; Codex, Muse,
and ACP harnesses run as structured subprocesses.

The browser polls snapshots; scimux does not stream terminal bytes and does
not put a terminal emulator in the page. Agent transcripts and protocol
records are the conversation source of truth. When evidence is incomplete,
the UI says so instead of inventing state.

Updates replace the web and muxer layers and reconnect existing workers.
Unexpected muxer restarts are recoverable. `scimux stop` deliberately retires
structured subprocesses while preserving scimux-owned Claude tmux sessions
for recovery.

## Data, accounts, and security

Read the [scimux privacy policy](PRIVACY.md) for data use, sharing, and
retention. It is also available offline in About and the Muse Contributor notice.

By default scimux listens only on `127.0.0.1:8787`. The web UI has no login:
anyone who can reach the listener can read conversations and answer approval
prompts. Do not bind it to an untrusted network. See [SECURITY.md](SECURITY.md)
for the security boundary and vulnerability-reporting address.

scimux never reads a harness credential file and never runs a vendor login
flow. It starts the CLI you already authenticated. Those CLIs make their own
network requests under your existing vendor account and terms; scimux is not
in that path.

scimux's own records stay under `~/.scimux`:

- `nodes.jsonl` — append-only activity metadata.
- `sessions/<node>.jsonl` — one plain-JSONL conversation log per chat.
- `sessions/archive/` — logs of deleted activities.
- `notes/<id>/note.json` — mutable synthesis notes and their references.
- `reference-media/blobs/<sha256>` and `reference-media/captures/<sha256>.json`
  — immutable, deduplicated image bytes and manifests captured for bookmarks
  and embedded note references.

Backups intended to preserve durable notes with images must include the
`reference-media/` directory as well as `notes/`; copying `note.json` alone is
not a media export.

The scimux project does not use your conversation history to train, fine-tune,
or distill models. Your selected provider's processing and training practices
depend on its terms, your plan, and settings.
scimux does not publish comparative harness benchmarks.

Team sharing never gives recipients control of your agent.
People with view access can read; people with comment access can also reply
to the human discussion. The unified sharing UI invites people with view
and comment access by default, without a permission dropdown; existing
read-only permissions remain enforced, including when a sharing sheet was opened
before a permission change. Their replies never go to your agent automatically.
Only you, as the chat owner, may use a reply as a prompt and explicitly send
it to your own agent. See the [team ownership boundary](docs/http-api.md#agent-ownership-boundary).

Shared chats appear in Activities and open in the normal chat panel. Human
replies appear in the owner's original timeline, including replies accepted
before the first native session seam when there are no earlier agent turns to
open in history. In a shared chat the owner can choose People or Agent; the
two destinations keep separate drafts, and
People is the default. Recipients can participate in the human discussion
when their access permits, but have no Agent destination. In the owner’s timeline,
your People comments and Agent prompts have distinct labels. A recipient can use
the header action to leave a shared chat and remove its local copy after
confirmation; the owner’s chat remains intact.

An owner can share a lane. Recipients receive that lane's chats, while archived chats in that lane stay private. A new chat started in the lane is shared automatically. Recipients see those chats together under the lane name. Leave lane removes the saved lane chats from this computer and does not delete the owner's chats.

When someone opens a chat shared with them, scimux shows a sharing notice above the conversation and in a collapsible Sharing notice in the chat header. It names the person who shared the chat and, when the saved copy includes them, the agents that produced responses, with links to those providers' terms. The notice is scimux's own label: it is not a message in the chat, and only the owner can send to the agent.

When People file support is available from both the app and relay, writable
participants can attach files to a discussion, including a message without
text. People files must be non-empty and at most 4 MiB each, with at most
16 files and 16 MiB per message. When support is unavailable, People remains
text-only and the composer explains the limitation. Files in the owner's
Agent draft stay separate from People files and changing destinations does
not send either draft.
Choosing Agent arms one send: when a send attempt is dispatched, the composer
returns to People. Pre-dispatch validation leaves the draft and Agent selection
in place. Disarming does not confirm delivery; a failed or unconfirmed Agent
send keeps its input for the owner to review before retrying. Drafts of a
removed chat are discarded; they are never inserted into a replacement chat.

All puts Mine first, with your own chats together, followed by a separate
group for each sharer and server. Sharers with identical display names stay
distinct. Shared with me shows received groups only. Group folds and unread
indicators persist across navigation and reconnects; received chats can also
be pinned in the native Pinned order while remaining in their owner's group.
Saved received conversations remain readable when their server is offline.

The owner's **Use as prompt** action is available while the local agent
thread is open; retained shared comments remain usable after sharing ends. It
prepares an editable Agent draft without sending it. Its source marker survives edits and draft restoration; erasing
the draft cancels the pending association. A confirmed send retains a link
to the exact resulting prompt, even if it was edited. A failed or uncertain
send does not claim delivery, and missing evidence can leave an outcome
unconfirmed. Confirmed links use the existing bounded navigation history;
repeated uses show numbered choices with short submitted-prompt previews.

Shared messages use the same bubble actions and timestamp display as ordinary
chats. A saved shared bookmark jumps to its exact message, loading earlier
history when needed; its comments are local annotations. If the source is no
longer available, the saved content remains and the jump reports that status.

Two optional operations can spend account quota and therefore default off:
the Claude usage probe and the Muse approval judge. Their switches are
computer-owned settings in the burger menu, not browser-local preferences.

The burger menu links each provider's privacy information beside its terms.
Provider retention and training depend on your account and settings. For
pi, opencode, and custom dsh providers, consult the provider you configured.
Starting a Muse Contributor chat or fork requires acknowledging its data-use
notice: Meta may retain content and use it for training, and confidential,
sensitive, or personal information must not be submitted. Contributor models
are never the automatic default. For Coding Harness Subscriptions, however,
Meta's account setting determines the data-use terms: Contributor Services
are the default regardless of model selection. Selecting a Standard model
alone does not disable training. scimux's model-based acknowledgment does
not verify or change that account setting. See the
[privacy policy](PRIVACY.md#muse-contributor-data-use).

scimux is independent and is not affiliated with or endorsed by Anthropic,
OpenAI, xAI, Meta, Anysphere, DeepSeek, GitHub, Microsoft, or the pi and opencode
projects. Their
names and marks identify compatible tools only. Your use of each harness and
model remains governed by its provider's terms.

## Everyday operations

```sh
scimux                         # start; default http://127.0.0.1:8787/
scimux stop                    # stop this instance cleanly
scimux stop -data /other/path  # stop an instance that uses another data directory
```

Use `scimux -h` for the complete flag reference. The JSON HTTP interface used
by the web page is documented in [docs/http-api.md](docs/http-api.md).

## Non-goals

scimux is not a scheduler, task queue, browser terminal, plugin host, or cloud
store. It manages only chats it started, and never takes over unrelated agent
processes or histories. It is a single-user supervisor for agents running on
your machine: invite colleagues to watch a chat live and weigh in, but your
agent takes orders from you alone. Colleagues on a team server can also talk
in shared groups and direct chats; no agent takes part in them.

## Development

```sh
env GOTOOLCHAIN=auto CGO_ENABLED=0 go build -o scimux ./cmd/scimux
env GOTOOLCHAIN=auto go test ./... # integration tests require tmux
node --test web/test/*.test.js web/test/testdata/team-e2e/unit/*.test.js   # Node 22+
env GOTOOLCHAIN=auto go vet ./...
```

The shipped application has no Node runtime dependency. See
[AGENTS.md](AGENTS.md) for architecture, privacy, dependency, fixture, and
testing invariants.

## Development disclosure

AI-enabled Software Engineering was used to realise this software, in particular through Claude, Codex, and Grok.

---

*scimux: because supervising ten conversations shouldn't take ten terminals.*
