# Crewhatch

A team chat where some of your teammates are AI. Name your team, pick who you need (CTO, Engineer, Marketer and more), then tag them in channels or message them privately. The Engineer works with the coding agent already on your own computer.

This is phase 1 of the build plan: the hard parts, working end to end as a web app.

## Start it

You need Docker.

```sh
cp .env.example .env     # then open .env and set POSTGRES_PASSWORD
docker compose up --build
```

Open http://localhost:8080, create your account, name your team and pick teammates.

Without a model, bots answer with a fixed reply and coding jobs still work. For real answers, set `CREWHATCH_MODEL` and one provider in `.env`, then start again. Set a spending limit with the provider first.

### Without Docker

You need Go 1.27, Node 22, pnpm 10 and PostgreSQL 16.

```sh
make all runners
export DATABASE_URL=postgres://user:password@localhost:5432/crewhatch
./bin/crewhatch
```

While changing the web app, run `pnpm dev` in `web/` beside the server and open http://localhost:5173.

## Share it with your team

1. Put the server behind an https address, for example with Caddy, and set `CREWHATCH_URL` to that address.
2. In the app, press **Invite people** and send the link.

Run one copy of the server. Live updates pass through its memory, so a second copy wouldn't see them yet.

## Connect a computer for coding jobs

Press **Connect a computer** in the app and follow the three commands it shows. You need Claude Code or Codex installed and signed in there.

- Jobs run only on the computer of the person who asked, with their own agent. An admin can't start one on yours.
- Only repositories you add can be used. The server learns their names, never their folders.
- Each job gets its own copy of the files on a new `crewhatch/…` branch. Your open files aren't touched, and nothing is pushed or merged.
- When a bot suggests a job, nothing runs until you press **Start on my computer**.
- Claude Code may read and edit files, and run a few read-only commands. To let it run your tests, allow that command when you add the repository: `crewhatch-runner repo add ~/code/shop --allow "Bash(npm test:*)"`.
- A coding agent can still read files that you can read. Don't add repositories whose contents you don't trust.

## What works, and what comes later

| Works now | Comes later |
|---|---|
| Accounts, teams, invite links, owner, admin and member | Guests, Google sign-in, password reset |
| Seven AI teammates with 22 skills | The other 25 roles, editing roles in the app |
| Channels, tags, private chats, unread marks, live updates | Threads, files, search, private channels, notifications |
| Choosing a tool for each category | Signing in to those tools, custom MCP servers, approvals |
| Coding jobs with Claude Code and Codex | Pull requests, other agents, a shared runner |
| | Bots asking each other, budgets, team memory |
| | The GPUI desktop app |

## Settings

| Name | What it does |
|---|---|
| `DATABASE_URL` | PostgreSQL address. Required. |
| `CREWHATCH_URL` | Where people open the app. Default `http://localhost:8080`. |
| `CREWHATCH_ADDR` | Where the server listens. Default `127.0.0.1:8080`. |
| `CREWHATCH_SIGNUP` | `open` or `invite`. |
| `CREWHATCH_MODEL` | The model's exact name. Required with a provider. |
| `CREWHATCH_PROVIDER` | `anthropic`, `openai` or `standin`. Chosen from the keys if empty. |
| `ANTHROPIC_API_KEY` | For Anthropic. |
| `OPENAI_API_KEY`, `OPENAI_BASE_URL` | For OpenAI, or any service that speaks its format. |
| `CREWHATCH_PROXIES` | Addresses of your https proxy, so sign-in limits count each person. Default: this machine. |
| `CREWHATCH_RUNNERS` | Folder of runner programs to hand out. Default `runners`. |

## How it's built

```
cmd/crewhatch          the server
cmd/crewhatch-runner   the program on each person's computer
internal/api           HTTP, live updates and permission checks
internal/chat          messages, and who may see them
internal/bots          what a bot knows, and when it answers
internal/jobs          coding jobs, server side
internal/runner        coding jobs, on the person's computer
internal/model         Anthropic, OpenAI format, and the stand-in
internal/db            schema and queries. Run `sqlc generate` after changing them.
roles/                 one folder per AI teammate: role.yaml and its skills
web/                   the web app
e2e/                   a pretend model for testing without a key
```

To add a teammate, copy a folder in `roles/` and edit it. The server checks every role when it starts and names any mistake.

## Tests

The tests make and remove their own databases, so point them at a PostgreSQL where they may do that.

```sh
export CREWHATCH_TEST_DATABASE=postgres://user:password@localhost:5432/postgres
make check test
```
