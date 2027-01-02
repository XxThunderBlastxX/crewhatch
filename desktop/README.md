# Desktop app

Crewhatch without a browser, in Rust with GPUI. It talks to the same server as the web app.

```sh
cd desktop
cargo run --release
```

`rust-toolchain.toml` pins the Rust version for this folder only, and `rustup` downloads it the first time. A first build takes a few minutes.

On a Mac, pack it to get notifications too, because macOS shows them only from a packed app:

```sh
./mac-app.sh
open target/Crewhatch.app
```

**What works:** signing in with an email and password, your teams, channels and private chats, older messages, and new messages and answers as they are written. You can send messages, tag teammates with `@`, reply in threads, and attach and save files. Notifications come when someone tags you, replies, answers or writes to you. You can search, approve or decline what a teammate wants to do, and start, follow and stop coding jobs. After a lost connection it catches up by itself.

**What doesn't yet:** adding people, settings, signing in with Google, and writing a coding job yourself. Ask an AI teammate for a job and it proposes one, or use "Open in the browser" at the top of a chat.

- **Search:** Cmd+K, or Ctrl+K on Windows and Linux. It finds chats, people, messages and files. The arrow keys move through the results and Enter opens one.
- **Old messages:** opening a result goes back through the chat until it reaches the message, up to about 5,000 messages. Further back than that it says so.
- **Approvals:** the card shows everything that will be done. The person who asked and the team's admins can say yes, for one day.
- **Coding jobs** run on your own computer through `crewhatch-runner`, as in the web app. Only the person who asked can start one. Admins can stop it too.

- **Writing:** Enter sends, Shift+Enter starts a new line. Files can be chosen, pasted or dropped on a chat: up to 10 in a message, 25 MB each. What you started to write stays in its chat until you quit the app.
- **When a message can't be sent** it stays at the end of the chat, with the reason and "Send again". It never arrives twice. Quitting the app loses it.
- **Notifications** stay quiet about the chat you're looking at. The list under "Notifications" keeps those from channels and threads. Opening one goes to its message.
- **Saved files** are marked as coming from someone else, as a browser does, so the system can warn before running one.
- **Addresses:** the server has to use `https`. Only a server on your own computer may use `http`.
- **Staying signed in:** the sign-in is kept in the system's password store: Keychain, Credential Manager or Secret Service. Your password is never kept. Without such a store the app asks each time.
- **The Keychain question on a Mac:** after every new build macOS asks whether the app may read its saved sign-in, because an unsigned build looks like a different program. A signed release won't do that.
- **Pictures in messages:** attached ones show. Ones linked from other sites stay links, and only web and email links open, as in the web app.

```sh
cargo test --release                # the tests
cargo test --release -- --ignored   # one more, which needs the internet
```

The teammates' faces come from the web app. After changing `web/src/looks.tsx`, draw them again with `bun desktop/assets/faces.mjs`.

With `--features drive` and `GPUI_KIT_DRIVER=stdin` a script can click and type in the window. `CREWHATCH_DESKTOP_PROFILE=test` keeps that sign-in apart from your own.

# Installers

| System | File | Works on |
| --- | --- | --- |
| Mac | `Crewhatch-<version>-mac.dmg` | macOS 11 or newer, Apple and Intel |
| Windows | `Crewhatch-<version>-windows-setup.exe` | 64-bit Windows 10 (1809) or newer. Installs for one person, with no administrator |
| Linux | `.deb` and `.tar.gz` | 64-bit PCs with Ubuntu 24.04, Debian 13 or anything newer, and a graphics driver with Vulkan |

**To make a release:**

1. Set the new `version` in `Cargo.toml`, run `cargo check` so `Cargo.lock` follows, and merge that into `main`.
2. Tag it: `git tag -s desktop-v0.1.0 -m "Crewhatch for desktop 0.1.0"` and `git push origin desktop-v0.1.0`.
3. GitHub builds, opens and tries all three, then puts them in a **draft** release with their checksums. Replace its text with the one in [release-notes](../release-notes), look at it and press Publish. Publish the matching server version first.

While the repository is private, only people who can see it can download from its releases. The app doesn't update itself yet: people install the new version over the old one.

To make one on your own computer, run `packaging/mac.sh`, `packaging/windows.sh` or `packaging/linux.sh` on that system. They end up in `target/installers`. In a private repository a release costs GitHub minutes, and Mac ones count ten times, Windows ones double.

## Without signing

They work, but the system warns people first:

- **Mac:** it says Apple couldn't check the app. Open it once, then go to System Settings, Privacy & Security, and press "Open Anyway". The Mac also asks about the Keychain again after every update.
- **Windows:** SmartScreen says it protected the PC. Press "More info", then "Run anyway".

## Switching signing on

Add these under the repository's Settings, Secrets and variables, Actions. The next `desktop-v` tag uses them, and nothing else has to change. Never put them in a file here or in a chat.

**Mac,** with a paid Apple Developer account:

| Secret | What it is |
| --- | --- |
| `MAC_CERTIFICATE` | A "Developer ID Application" certificate with its key, exported as a `.p12` and turned into text: `base64 -i certificate.p12 \| pbcopy` |
| `MAC_CERTIFICATE_PASSWORD` | The password you gave that export |
| `NOTARY_KEY` | The text of a team key (`.p8`) from App Store Connect, Users and Access, Integrations. Apple checks each release with it |
| `NOTARY_KEY_ID` | That key's ID |
| `NOTARY_ISSUER` | The issuer ID on the same page |

**Windows,** with a certificate kept by a service that works without a person present. [jsign](https://ebourg.github.io/jsign/) does the signing and explains what each service needs:

| Secret | What it is |
| --- | --- |
| `WINDOWS_SIGN_STORETYPE` | The service, such as `ESIGNER` (SSL.com), `DIGICERTONE` or `CERTUMCLOUD`. This one switches signing on |
| `WINDOWS_SIGN_STOREPASS` | How to sign in to it |
| `WINDOWS_SIGN_ALIAS` | Which certificate, where the service asks |
| `WINDOWS_SIGN_KEYSTORE`, `WINDOWS_SIGN_KEYPASS` | Only where the service asks |

Microsoft's own service, Azure Artifact Signing, is cheaper, but takes single developers only from the USA and Canada, and companies also from the EU and the UK. It hands out short-lived passwords, so it needs one more step in the workflow. Even a signed Windows app can show a warning until enough people have installed it.

# The trial

`examples/trial.rs` is one screen that checked whether GPUI can do what a chat app needs.

```sh
cargo run --release --example trial --features profiler                      # open the trial channel
TRIAL=scroll cargo run --release --example trial --features profiler         # measure scrolling, then quit
TRIAL=hindi cargo run --release --example trial --features profiler,drive    # compose a Hindi word
```

`trial.txt` is what the typing check types, and says how to run it. GitHub runs it and the app's tests on Windows whenever this folder changes. Keep the window in front while measuring, because macOS stops drawing when a window is hidden or the screen is locked.

## Result, 1 January 2027

GPUI passed, so the app is built with it.

GPUI 0.3.0 with GPUI Kit 1.2.0. The scrolling numbers come from four 24-second runs on the Mac.

| Check | Mac (M2 Pro) | Linux | Windows |
| --- | --- | --- | --- |
| 10,000 messages scroll while a teammate writes | Passed. 117 to 119 frames a second on a 120 Hz screen, with 4 to 11 of about 2,800 frames slower than 16.7 ms | Not measured, no graphics card | Works, at about 29 frames a second with no graphics card |
| English, Hindi, mentions, copy and paste | Passed | Passed, composing not tried | Passed, composing not tried |
| The same screen opens | Passed | Passed on Debian 13. Blank on Debian 12 | Passed on Windows Server 2025 |

- **Pauses:** each run paused for up to 0.1 seconds, and in the two runs that recorded when, that was as the window opened. One run also paused for 1.3 seconds. It didn't happen again and the cause isn't known.
- **Hindi** was typed by a script, and composed step by step through the same calls an input method makes. Nobody has typed it on a real Hindi keyboard yet.
- **Linux** ran in a container on a virtual screen, drawn by the processor. Debian 12's software graphics driver (Mesa 22) gave a blank window and Debian 13's (Mesa 25) didn't. A real computer with an older driver still needs a try.
- **Windows** ran on a GitHub machine. Its speed on a real PC isn't known.
- **A pasted mention turned into plain text.** The app now marks every whole name after an `@`, pasted or typed.
- **Size:** the Mac program is 23 MB and used about 120 MB of memory while scrolling. A first build takes under two minutes and about 1.4 GB of disk.
