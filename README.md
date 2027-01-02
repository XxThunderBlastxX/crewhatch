# Crewhatch

A team chat where some of your teammates are AI. Name your team, pick who you need (CTO, Engineer, Marketer and more), then tag them in channels or message them privately. The Engineer works with the coding agent already on your own computer.

Phases 1 to 4 of the build plan are in: the web app with coding jobs, threads, files, search, notifications, private channels and guests, teammates that use real tools, and teammates that ask each other for help.

## Start it

You need Docker.

```sh
cp .env.example .env     # then open .env and set POSTGRES_PASSWORD and CREWHATCH_SECRET
docker compose up --build
```

Open http://localhost:8080, create your account, name your team and pick teammates.

Then open **Settings** and connect an AI provider. Until you do, teammates answer with a fixed reply, and coding jobs still work.

### Without Docker

You need Go 1.27, Bun 1.4 and PostgreSQL 16 with its standard extensions (search uses `pg_trgm`).

```sh
make all runners
export DATABASE_URL=postgres://user:password@localhost:5432/crewhatch
./bin/crewhatch
```

While changing the web app, run `bun dev` in `web/` beside the server and open http://localhost:5173.

## Connect an AI provider

Each team sets up its own, under **Settings**. Owners and admins can change it.

1. Set a spending limit with the provider.
2. Press **Connect** next to Anthropic, OpenAI, Google or OpenRouter, and paste a key. It is checked before it is saved.
3. Pick a model. It gets one short test, because teammates need a model that can chat and use tools.

You can connect several providers and switch between them. Keys are stored encrypted with `CREWHATCH_SECRET`, and nobody can read them back.

**Another server** is for Ollama, vLLM, a gateway, or anything else that speaks the OpenAI or Anthropic format. An address inside your own network must first be listed in `CREWHATCH_LOCAL_TOOLS`. For Ollama on the same computer as Docker Desktop, that is `host.docker.internal:11434`, and the address in the app is `http://host.docker.internal:11434/v1`.

Keys in `.env` from earlier versions do nothing any more, so you can delete them there.

To try it without an account, run `KEY=demo-key bun e2e/fake-model.mjs`, start the server with `CREWHATCH_LOCAL_TOOLS=127.0.0.1:4010`, and connect `http://127.0.0.1:4010` in the Anthropic format with the key `demo-key`.

## Share it with your team

1. Put it on a server with an https address. [deploy/README.md](deploy/README.md) goes through it step by step, with Docker, a certificate, daily backups, and moving the data you already have. It also shows how to use your own Caddy or other reverse proxy.
2. In the app, press **Invite people** and send the link.

Run one copy of the server. Live updates pass through its memory, so a second copy wouldn't see them yet.

## Passwords and Google sign-in

**Forgotten passwords.** Name your mail server in `.env` (`CREWHATCH_SMTP_HOST`, `CREWHATCH_MAIL_FROM`, and usually a user and password), and people can ask for a link on the sign-in screen. It works once, for one hour. The mail server must offer encryption, unless it runs on the same machine.

Without a mail server, whoever runs Crewhatch makes the link and passes it on:

```sh
docker compose exec crewhatch crewhatch reset-link person@example.com
```

Admins of a team can't make one in the app, because the link opens that person's private chats and other teams too. A new password signs the person out everywhere else. Computers connected for coding jobs stay connected.

**Google.** The button shows once both settings are there:

1. In the [Google Cloud console](https://console.cloud.google.com/apis/credentials), create an OAuth client of the type "Web application".
2. Add the redirect address `CREWHATCH_URL` + `/api/auth/google/callback`, for example `https://chat.example.com/api/auth/google/callback`.
3. Put the client ID and secret in `.env` as `CREWHATCH_GOOGLE_ID` and `CREWHATCH_GOOGLE_SECRET`, then start again.

Someone who already has a password signs in with it once to connect Google. With `CREWHATCH_SIGNUP=invite`, new people still need an invite link.

To try both without accounts, run `go run ./e2e/fake-accounts` and start the server with `CREWHATCH_SMTP_HOST=127.0.0.1:4031`, `CREWHATCH_MAIL_FROM=crew@example.test`, `CREWHATCH_GOOGLE_ID=demo`, `CREWHATCH_GOOGLE_SECRET=demo` and `CREWHATCH_GOOGLE_ISSUER=http://127.0.0.1:4030`. Emails are printed in its window.

## Threads, files, search and notifications

- **Threads.** Reply to any message in a thread beside the channel. A teammate you tag in a thread reads that thread, not the rest of the channel, and answers there.
- **Files.** Attach, paste or drop up to 10 files a message, 25 MB each and 5 GB a team. Only people who can see the chat can open them. Whoever sent a file, or an admin in that chat, can delete it.
- Teammates can read text, code, CSV, Excel and Word files from the chat they answer in. They can't read pictures or PDFs yet.
- **Search** (Ctrl or Cmd and K) looks through the messages and file names you may see. It doesn't look inside files.
- **Notifications** list tags, replies in your threads, answers, approvals and ended coding jobs. Pop-ups are off until you turn them on in each browser. They need an https address or localhost, and Crewhatch open in a tab.

Files are kept in PostgreSQL, so one backup covers them too. Leave disk space for them.

## Private channels and guests

- **Private channels** are for the people in them. Nobody else finds them, not in search or by name, and that includes owners and admins. Anyone on the team who is in one can add teammates. Its maker, or an admin who is in it, can remove people.
- AI teammates can be tagged in a private channel. What they save to memory there stays in that channel.
- **Guests** are people from outside, such as a client. An admin picks their channels under **People and invites**. They read everything in those channels, also what was written before, and see nothing else of the team. They have no direct messages.
- When a guest asks an AI teammate, it answers without the team's tools or memory. When someone on the team asks it in the same channel, it can use both, and the guest reads the answer. The channel's header shows when guests are there.
- A guest link works once. Send a guest another one to add channels, or a member link to bring them onto the team.
- A channel can't change between public and private later.

## Connect a computer for coding jobs

Press **Connect a computer** in the app and follow the three commands it shows. You need Claude Code, Codex or OpenCode installed and signed in there. The app lists the ones it finds and says what is wrong with any it can't use.

- **Pick the agent and model** when you start a job, or on the card when a bot suggests one. The models come from the agent itself, so they are the ones your account has. Claude Code and Codex also let you pick how hard they think. Your last choice on each computer is remembered in your browser.
- Jobs run only on the computer of the person who asked, with their own agent. An admin can't start one on yours.
- Only repositories you add can be used. The server learns their names, never their folders.
- Each job gets its own copy of the files on a new `crewhatch/…` branch. Your open files aren't touched, and nothing is pushed or merged.
- When a bot suggests a job, nothing runs until you press **Start on my computer**.
- Claude Code and OpenCode may read and edit files, and run a few read-only commands. To let them run your tests, allow that command when you add the repository: `crewhatch-runner repo add ~/code/shop --allow "Bash(npm test:*)"`. Codex runs commands in its own sandbox instead.
- OpenCode is kept to the job's own files, even if the project's settings allow more. It is started through the [Agent Client Protocol](https://agentclientprotocol.com).
- Claude Code and Codex can still read files that you can read, and a command you allowed, in any of them, can do anything you can. Don't add repositories whose contents you don't trust.

## Give teammates their tools

Message a teammate, then press **Set up tools**. An owner or admin picks one tool for each category.

- **Built-in Excel file** needs no other account. HR records, CRM and hiring each start with a ready-made file. You can download it, use your own instead, or undo the last change.
- **Anything with an MCP address** connects with that address and a key, including your own software. Set `CREWHATCH_SECRET` first, so keys can be stored encrypted. Tools that only allow signing in through a browser window (OAuth) can't be connected yet.

What a teammate may do is decided for each action: it goes ahead, asks first, or is off. Reading starts as "goes ahead" and changing starts as "asks first". The tool itself says which is which, so look through the list when you connect one.

- When an action asks first, a card shows exactly what would happen. The person who asked, or an admin who can see that chat, approves it within a day.
- HR records, hiring, payroll and contracts are private. Until an admin shares one, only owners and admins can use it, and only in a private chat with the teammate.
- **Tool activity** in the sidebar shows admins every use. For other people's private chats it only says which tool was used.
- Tool servers inside a private network are refused unless you list them in `CREWHATCH_LOCAL_TOOLS`.

Under each answer you see which tools it really came from. If an answer gives a link and no tool was used for it, Crewhatch says so, because a model can make up a source. A connected tool that fails twice for one question isn't tried again for it.

To try connecting a tool without an account, run `go run ./e2e/fake-hr`, start the server with `CREWHATCH_LOCAL_TOOLS=127.0.0.1:4020`, and connect `http://127.0.0.1:4020/mcp` with the key `demo-key`.

## Teammates that ask each other

When a teammate needs something another one handles, it asks. The Engineer gets prices from the Marketer, for example. Each request shows as a card in the chat, so everyone can follow it.

- The teammate that is asked sees only the request, not the rest of the chat. It can answer, ask one question back, or decline.
- It works for the person who asked first, in the same chat. So nobody gets private records by sending another teammate for them.
- **Stop** under your message ends every step it set off. Coding jobs that already run have their own Stop.
- One message can set off 8 requests, at most 3 deep, and has 10 minutes and one shared budget. Then the teammates say what is left.
- Under **Usage and limits**, admins see what was used this month and change the limits. They get a warning at 80%. One answer can go a little over a limit, because its size is known only afterwards. Set a spending limit with your model provider too.

**Team memory** holds notes that teammates read before they answer. Start your message with `remember` or `please remember` after the teammate’s tag, for example `@Marketer remember that we use British English`. In a direct chat you can omit the tag. Only that teammate can save a note for that message. Delegated replies and automatic follow-ups after tool actions cannot save notes. You can also add a note yourself. A note is for the whole team, one channel, one teammate, or only you.

- What you say in a private chat is only ever saved for you, until you share it.
- Teammates that can use private records, such as HR, never write to the shared memory. Nor does any teammate in a task that used such records. Don't put those facts in yourself either, because the app can't recognise them in ordinary chat.
- You can edit or delete notes that came from you. Admins can do that for every shared note.

### Optional semantic memory

Crewhatch can find older notes by meaning using [pgvector](https://github.com/pgvector/pgvector) and a local [Ollama](https://ollama.com/library/all-minilm) embedding model. This changes which notes a teammate reads. The rules for saving and sharing notes stay the same.

For a local Docker installation, back up your database first. Add this line to `.env` on macOS or Linux. If you already set `COMPOSE_FILE`, append `:compose.vector.yaml` to it instead. On Windows use `;` as the separator.

```sh
COMPOSE_FILE=compose.yaml:compose.vector.yaml
```

Run `docker compose up -d --build`. The first run builds pgvector for PostgreSQL 16 Alpine, starts Ollama without a published port and downloads `all-minilm:22m`. Check `docker compose logs model` for the download result and `docker compose logs crewhatch` for “semantic memory enabled”. To retry the download, run `docker compose run --rm model`.

- A teammate considers the 500 newest notes it has permission to see. Crewhatch embeds up to 32 uncached notes per turn, so a large collection needs several turns to warm up. The five closest matches come first, and the newest other notes fill the rest of the 8 KB it can read. A team whose notes all fit loses none.
- Only the local embedding service receives the lookup text and the eligible notes it needs to index. Selected notes still go to the team's chat model as part of its prompt. Edits invalidate the old vector and deleting a note removes its vector. The cache holds no copy of the query.
- If embeddings fail or the extension is unavailable, teammates use recent notes. To switch off ranking, set `CREWHATCH_EMBED_URL` to an empty string in the overlay and recreate the app. Keep the pgvector database image for existing databases and restores, since the cache uses the extension.
- Without Compose, install pgvector in PostgreSQL 16, enable `CREATE EXTENSION vector` in the app database, run `ollama pull all-minilm:22m` and set `CREWHATCH_EMBED_URL=http://127.0.0.1:11434` on the server. Leave it unset for ordinary PostgreSQL.

## What works, and what comes later

| Works now | Comes later |
|---|---|
| Accounts, teams, invite links, owner, admin, member and guest, password reset, Google sign-in | Checking emails at sign-up, changing your email |
| Seven AI teammates with 22 skills | The other 25 roles, editing roles in the app |
| Channels, private channels, tags, private chats, threads, files, search, notifications, live updates | Pop-ups while the app is closed, teammates reading pictures and PDFs |
| AI provider and model for each team, set up in the app | A different model for each teammate |
| Built-in Excel files, tools with an MCP address, approvals, activity log | Browser sign-in (OAuth) for tools, personal connections, built-in team files, deleting Excel rows |
| Coding jobs with Claude Code, Codex and OpenCode, with a choice of model | Pull requests, other agents, a shared runner |
| Teammates asking each other, limits, Stop, team memory | Scheduled tasks |
| | The GPUI desktop app |

## Settings

| Name | What it does |
|---|---|
| `DATABASE_URL` | PostgreSQL address. Required. |
| `CREWHATCH_URL` | Where people open the app. Default `http://localhost:8080`. |
| `CREWHATCH_ADDR` | Where the server listens. Default `127.0.0.1:8080`. |
| `CREWHATCH_SIGNUP` | `open` or `invite`. |
| `CREWHATCH_SECRET` | Encrypts the keys of AI providers and connected tools. At least 32 characters. |
| `CREWHATCH_LOCAL_TOOLS` | Tool and model servers allowed inside your private network, as `host:port` with commas between. |
| `CREWHATCH_SMTP_HOST` | Your mail server and port, such as `smtp.example.com:587`. Port 465 works too. |
| `CREWHATCH_SMTP_USER`, `CREWHATCH_SMTP_PASSWORD` | Its login, if it needs one. |
| `CREWHATCH_MAIL_FROM` | The address emails come from. Required with a mail server. |
| `CREWHATCH_GOOGLE_ID`, `CREWHATCH_GOOGLE_SECRET` | Turn on Google sign-in. |
| `CREWHATCH_PROXIES` | Addresses of your https proxy, so sign-in limits count each person. Default: this machine. |
| `CREWHATCH_SOURCE` | Where the source code of your copy is, if you changed it. Default: this repository. |
| `CREWHATCH_RUNNERS` | Folder of runner programs to hand out. Default `runners`. |

## How it's built

```
cmd/crewhatch          the server
cmd/crewhatch-runner   the program on each person's computer
internal/api           HTTP, live updates and permission checks
internal/chat          messages, and who may see them
internal/bots          what a bot knows, when it answers, whom it asks, limits and memory
internal/tools         the one way bots reach tools: rules, keys, approvals, Excel, MCP
internal/jobs          coding jobs, server side
internal/runner        coding jobs, on the person's computer
internal/model         Anthropic, OpenAI format, and the stand-in
internal/providers     which provider and model each team uses
internal/mail          the few emails it sends
internal/db            schema and queries. Run `sqlc generate` after changing them.
roles/                 one folder per AI teammate: role.yaml and its skills
web/src/looks.tsx      the animal each teammate is drawn as, named by `look` in role.yaml
web/                   the web app
licences/              collects the licences of everything built in, for /licences.txt
deploy/                https, backups and the guide for running it on a server
e2e/                   a pretend model, HR tool, Google and mail server, for testing without accounts
```

To add a teammate, copy a folder in `roles/` and edit it. The server checks every role when it starts and names any mistake.

## Tests

The tests make and remove their own databases, so point them at a PostgreSQL where they may do that.

```sh
export CREWHATCH_TEST_DATABASE=postgres://user:password@localhost:5432/postgres
make check test
```

For the semantic memory tests, use PostgreSQL with pgvector available and set `CREWHATCH_TEST_VECTOR=1`. Set `CREWHATCH_TEST_OLLAMA=http://127.0.0.1:11434` as well to check ranking with the real local embedding model and synthetic notes.

## Licence

Copyright (C) 2026 Koustav Mondal. Crewhatch is free software under the [GNU Affero General Public License, version 3](LICENSE), and comes without any warranty.

In short, and without replacing the licence:

- You may run it, change it and share it, also at work and for money.
- If you pass on a copy, changed or not, pass on its source code under the same licence.
- If people use your changed version over a network, they must be able to get its source code. Publish your changes and put the address in `CREWHATCH_SOURCE`. The app then links there, on the sign-in page and in the menu under the team's name.

The licences of everything Crewhatch is built with are in the app under **Licences**, at `/licences.txt`, and come with the desktop app.
