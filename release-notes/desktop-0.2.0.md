Coding jobs are clearer before and after you decide on them. This goes with server 0.2.0, so update the server first.

You need an account on your team's Crewhatch server, and the server's address. If you sign in with Google, use the browser for now.

## What's new

- A coding job that waits for your go-ahead shows its whole task. Before, the end could be hidden.
- A job you decline says "Not started" instead of "Stopped".
- Job cards show the agent, its model and how hard it thinks, and know OpenCode.
- **Source code** in the team menu opens the code. Crewhatch is free software under the AGPL, version 3.

## Updating

Quit Crewhatch and install this version over the old one. You stay signed in. A Mac may ask for your Mac password so that the new version can read its saved sign-in. Press **Always Allow**.

## Which file to pick

| Your computer | File |
| --- | --- |
| Mac, macOS 11 or newer | `Crewhatch-0.2.0-mac.dmg` |
| Windows 10 (version 1809) or newer, 64-bit | `Crewhatch-0.2.0-windows-setup.exe` |
| Ubuntu 24.04, Debian 13 or newer, 64-bit PC | `Crewhatch-0.2.0-linux-amd64.deb` |
| Another recent Linux, 64-bit PC | `Crewhatch-0.2.0-linux-amd64.tar.gz` |

## Installing

The app isn't signed yet, so Mac and Windows warn you, also when you update. Only go on if you got the file from this page.

**Mac**
1. Open the `.dmg` and drag Crewhatch into Applications.
2. Open Crewhatch. The Mac says it can't check the app. Close that message.
3. Go to System Settings, Privacy & Security, scroll down and press **Open Anyway**.

The Mac may also ask whether Crewhatch can use your Keychain. That is where it keeps you signed in. It never stores your password.

**Windows**
1. Open the setup file. If Windows says it protected your PC, press **More info**, then **Run anyway**.
2. Follow the steps. You don't need to be an administrator.

**Ubuntu and Debian**

```sh
sudo apt install ./Crewhatch-0.2.0-linux-amd64.deb
```

**Another Linux:** unpack the `.tar.gz` and follow the README inside. You need a graphics driver with Vulkan.

## Not in the app yet

Adding people, settings, signing in with Google, writing a coding job yourself, and picking its agent or model. Use Crewhatch in the browser for those.

The app doesn't update itself. To update, install the new version over the old one.

## Not tried yet

Macs with an Intel chip, and the `.tar.gz`. If something doesn't work there, please tell us.

`checksums.txt` lets you check that a file arrived complete.
