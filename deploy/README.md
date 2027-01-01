# Put Crewhatch on a server

At the end, your team opens Crewhatch at your own https address, in the browser and in the desktop app. The certificate renews itself, and a backup is made every day.

There are three ways to run it. All use Docker.

| You have | Do |
|---|---|
| A new server | This guide from top to bottom. Caddy comes with it and looks after https. |
| A server with its own Caddy, nginx or other reverse proxy | This guide, with [your own reverse proxy](#use-your-own-reverse-proxy) in step 4. |
| Your own PostgreSQL and reverse proxy | [Only the Docker image](#only-the-docker-image). |

Commands marked **server** run on the server, in the `crewhatch` folder once you have it. Replace `chat.example.com` with your address everywhere.

## What you need

- **A server** with Ubuntu 24.04, 2 processors, 4 GB of memory and a public IPv4 address. Any hosting company will do. For the disk, plan for 20 GB plus about eight times what your team's files take up, because seven days of backups are kept beside them.
- **A web address**, such as `chat.example.com`, from a domain you own.

## 1. Point the address at the server

Where you manage the domain, add an **A record** for `chat.example.com` with the server's IPv4 address. Add an AAAA record only if the server has IPv6 as well.

Wait until this prints the server's address:

```sh
dig +short chat.example.com
```

Don't go on before it does. The certificate can't be issued until then, and too many failed tries make you wait.

## 2. Prepare the server

Sign in with `ssh root@chat.example.com`.

1. Install Docker by following [Docker's steps for Ubuntu](https://docs.docker.com/engine/install/ubuntu/#install-using-the-repository).
2. Let in only SSH and the web (**server**):

   ```sh
   ufw allow OpenSSH && ufw allow 80/tcp && ufw allow 443 && ufw enable
   ```

   If your hosting company has its own firewall, open the same ports there: 22, 80 and 443.

## 3. Get the code

**Server:**

```sh
git clone https://github.com/XxThunderBlastxX/crewhatch.git && cd crewhatch
```

If GitHub asks for a username, the repository is private. Then the server needs its own key, which can only read:

1. Make one and show it (**server**):

   ```sh
   ssh-keygen -t ed25519 -N "" -f ~/.ssh/id_ed25519 && cat ~/.ssh/id_ed25519.pub
   ```

2. On GitHub, open the repository's **Settings → Deploy keys → Add deploy key**, paste that line, and leave "Allow write access" off.
3. Fetch the code with that key (**server**):

   ```sh
   git clone git@github.com:XxThunderBlastxX/crewhatch.git && cd crewhatch
   ```

## 4. Write the settings

**Server:**

```sh
deploy/setup.sh chat.example.com
```

This writes `.env` with new secrets, and switches on https and backups. With a reverse proxy of your own, use `deploy/setup.sh --own-proxy chat.example.com` and set it up [as shown below](#use-your-own-reverse-proxy).

 **Copy the whole file into your password manager now.** Backups don't contain `CREWHATCH_SECRET`, and without it the keys of your AI provider and tools can't be read again.

Bringing your data from another computer? Do [that section](#bring-your-data-from-another-computer) instead of step 5.

## 5. Start it

**Server:**

```sh
docker compose up -d
```

This downloads the finished image. If none is published that you may download, it says "denied" and builds one from the code instead, which takes several minutes. Then open `https://chat.example.com` and **create your account straight away**: the first account needs no invite, and after that everyone else does.

Make the first backup and see that it works (**server**):

```sh
docker compose exec backup sh /backup.sh now
```

Then connect your AI provider under **Settings**, and send teammates a link with **Invite people**. In the desktop app, the server address is `https://chat.example.com`.

Email for forgotten passwords and Google sign-in are optional. The [main README](../README.md#passwords-and-google-sign-in) says which lines of `.env` they need. After changing `.env`, run `docker compose up -d`.

## Use your own reverse proxy

`deploy/setup.sh --own-proxy chat.example.com` leaves out the Caddy that comes with Crewhatch. If Crewhatch's own Caddy is running already, stop it with `docker compose rm -sf https`, then change the line in `.env` to `COMPOSE_PROFILES=`. Crewhatch then waits at `127.0.0.1:8080`, which only the server itself can reach.

**Caddy on the server.** [Install it](https://caddyserver.com/docs/install#debian-ubuntu-raspbian), add this to `/etc/caddy/Caddyfile`, and run `systemctl reload caddy`. It gets and renews the certificate by itself.

```caddy
chat.example.com {
	encode zstd gzip
	header Strict-Transport-Security "max-age=31536000"
	reverse_proxy 127.0.0.1:8080
}
```

**Caddy in Docker.** `127.0.0.1` means something else inside a container. Connect yours to Crewhatch's network, and write `reverse_proxy crewhatch:8080` instead:

```sh
docker network connect crewhatch_default YOUR_CADDY_CONTAINER && docker restart YOUR_CADDY_CONTAINER
```

If yours starts with Docker Compose, put this in its `compose.yaml` instead, so the connection is still there after an update. It assumes that the service is called `caddy`:

```yaml
services:
  caddy:
    networks: [default, crewhatch]
networks:
  crewhatch:
    name: crewhatch_default
    external: true
```

**Another proxy,** such as nginx or Traefik, has to:

- serve https at exactly the address in `CREWHATCH_URL`, and pass the `Host` header on unchanged
- let WebSockets through, for live messages
- accept uploads of 25 MB
- put the visitor's address in `X-Forwarded-For`, replacing whatever the visitor sent. Otherwise people can get around the sign-in limits.

If the proxy reaches Crewhatch from an address outside `127.0.0.1`, `172.16.0.0/12` and `192.168.0.0/16`, add it to `CREWHATCH_PROXIES` in `compose.yaml`.

## Only the Docker image

For people who have PostgreSQL 16 and a reverse proxy already. You look after backups yourself. This needs the published image; to build it, run `docker build -t ghcr.io/xxthunderblastxx/crewhatch .` in the code.

Put the settings in a file, `crewhatch.env`, that only you can read:

```sh
DATABASE_URL=postgres://user:password@db.example.com:5432/crewhatch
CREWHATCH_URL=https://chat.example.com
CREWHATCH_SIGNUP=invite
CREWHATCH_SECRET=
CREWHATCH_PROXIES=127.0.0.1,172.16.0.0/12,192.168.0.0/16
```

Fill in `CREWHATCH_SECRET` with the output of `openssl rand -hex 32`, and keep a copy. Then start it:

```sh
docker run -d --name crewhatch --restart unless-stopped --env-file crewhatch.env -p 127.0.0.1:8080:8080 ghcr.io/xxthunderblastxx/crewhatch:latest
```

The database user must own the database, because Crewhatch creates its tables and turns on `pg_trgm` there. All settings are in the [main README](../README.md#settings).

## Bring your data from another computer

This moves accounts, chats, files and settings, for example from the Mac where you tried Crewhatch. Do it before anyone uses the server, because it replaces what is there.

1. On the old computer, in its `crewhatch` folder, stop Crewhatch so nothing is added meanwhile, then save everything to a file:

   ```sh
   docker compose stop crewhatch
   docker compose exec -T db pg_dump -U crewhatch -Fc crewhatch > crewhatch-move.dump
   scp crewhatch-move.dump root@chat.example.com:crewhatch/backups/
   ```

2. In the server's `.env`, replace the value of `CREWHATCH_SECRET` with the one from the old computer's `.env`. Leave the other lines alone. Update the copy in your password manager.
3. **Server:**

   ```sh
   docker compose up -d
   deploy/restore.sh backups/crewhatch-move.dump
   ```

4. Open `https://chat.example.com` and sign in with your usual email and password. When all is there, delete `crewhatch-move.dump` in both places. It holds everyone's chats.

Afterwards:

- Computers connected for coding jobs know the old address, so connect them again in the app.
- Model and tool servers on the old computer or its network, such as Ollama, can't be reached from the server.
- Leave the old copy stopped. Messages written there won't reach the server.

## Backups

One is made each day in `backups/` and read back in full before it counts. Seven days are kept; `BACKUP_DAYS` in `.env` changes that. They hold everything except `.env`: chats, private channels and files. Treat them as you would the chats themselves.

**Keep copies somewhere else.** If the server is lost, so are the backups on it. Run this on your own computer, every week or on a schedule:

```sh
rsync -av --ignore-existing root@chat.example.com:crewhatch/backups/ ~/crewhatch-backups/
```

**Check on them** now and then (**server**). `backup` should say "healthy". "Unhealthy" means there is none from the last 26 hours, and the second command says why. Nobody is told automatically.

```sh
docker compose ps
docker compose logs --tail 20 backup
```

**Go back to one** (**server**):

```sh
deploy/restore.sh backups/crewhatch-20270102-030000.dump
```

It loads the backup beside the live data, tells you what is in it, and asks before switching. What was there before is kept until you delete it with the command it prints. Everything since the backup is undone: new messages are gone, people removed since then are back in, and older passwords work again.

**After losing the server,** do steps 1 to 4 on a new one, but put your saved `.env` in place instead of running `setup.sh`. Then run `mkdir -p backups`, copy your newest backup into it, and run the two commands from step 3 of [Bring your data](#bring-your-data-from-another-computer) with its name.

## Update to a new version

**Server:**

```sh
docker compose exec backup sh /backup.sh now
git pull
docker compose pull && docker compose up -d --force-recreate
docker image prune -f
```

If `pull` says "denied", your server builds its own image. Then use this as the third line:

```sh
docker compose up -d --build --force-recreate
```

To stay on one version, set `CREWHATCH_VERSION` in `.env`, for example to `0.1.0`. Going back to an older version can fail after the database has changed, so restore the backup from before the update too.

People see a pause of some seconds. Coding jobs and answers that are running at that moment may stop.

Ubuntu's own updates install themselves, but some need a restart. Crewhatch starts again by itself after one.

## Publish the Docker image

For whoever maintains this repository. Tag `main` with the next version and push the tag:

```sh
git tag -s server-v0.1.0 -m "Server 0.1.0" && git push origin server-v0.1.0
```

GitHub builds the image, starts it once, and publishes it for Intel and ARM servers as `0.1.0` and `latest`. The first time, the package is private. Open it under **Packages** on your GitHub profile, then **Package settings → Change visibility → Public**, so that others can download it. It can't be made private again.

## When something doesn't work

| What you see | What to do |
|---|---|
| The browser can't connect | `dig +short chat.example.com` must print the server's address, and ports 80 and 443 must be open in both firewalls. |
| A certificate warning | `docker compose logs --tail 30 https` says why there is no certificate. Nearly always it is the address or port 80. |
| An error 502 | Crewhatch isn't running. See `docker compose logs --tail 30 crewhatch`. |
| The build stops or is "killed" | Too little memory. Building failed with 2 GB when we tried it, so use 4 GB, or the published image. |
| "address already in use" | Another web server has port 80 or 443. Stop it, for example with `systemctl disable --now nginx`, or keep it and [use it for Crewhatch](#use-your-own-reverse-proxy). |
| Someone forgot their password | `docker compose exec crewhatch crewhatch reset-link person@example.com` |

Run one copy of the server only. Live updates pass through its memory.
