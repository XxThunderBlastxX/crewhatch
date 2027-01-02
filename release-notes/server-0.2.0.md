Pick which coding agent does the work, and trust what your AI teammates tell you about it.

## New

- **Pick the coding agent and its model.** Choose between Claude Code, Codex and the new OpenCode when you start a coding job, or on the card when a teammate suggests one. The models come from the agent on your own computer. Claude Code and Codex also let you pick how hard they think.
- **An agent that can't work says why,** for example that it needs a sign-in.
- **See where an answer came from.** Each answer shows which connected tools it used. If it gives a link that no tool stands behind, Crewhatch says so.
- **Find notes by meaning,** if you switch it on. It uses a small model on your own server. See "Optional semantic memory" in the README.

## Better

- A teammate can't claim that a coding job is ready or finished when there is none. If it forgets to create one, Crewhatch asks it again, and otherwise tells you that nothing will run.
- A job card shows the whole task before you approve it.
- A job you decline says "Not started", and one you stop while it waits for your computer no longer runs later.
- Teammates know which branch a job's work is on, and that it is committed there.
- When something needs your approval, the answer says that it is waiting. Before, a teammate could say it was already done.
- A teammate saves a note only when your message starts with "remember".
- A connected tool that fails twice for one question isn't tried again for it. People waited nearly two minutes before.

## Updating

1. Update the server. This makes a backup first:

   ```sh
   docker compose exec backup sh /backup.sh now
   git pull
   docker compose pull && docker compose up -d --force-recreate
   ```

   The database changes by itself. To go back to 0.1.1 later, restore that backup too.

2. Update the runner on each computer that does coding jobs. Stop `crewhatch-runner`, then download it again over the old one. Press **Connect a computer** to see the command, and do only the download step. Your pairing and repositories stay.

   An older runner keeps working, but it can't offer models or OpenCode.

## Good to know

- Some AI models still forget to create a coding job now and then. You are told so, and can ask again.
- In the desktop app you can't pick the agent or model yet. Use the browser for that.
- OpenCode's own thinking levels can't be picked yet.
- Claude Code with a picked model was only tried with a stand-in. If it doesn't work for you, please tell us.
